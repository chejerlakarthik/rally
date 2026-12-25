#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/../.."
source .github/scripts/revision-image.sh

fail() {
  echo "FAIL: $*" >&2
  exit 1
}

expect_failure() {
  if "$@"; then
    fail "expected failure: $*"
  fi
}

repo=australia-southeast1-docker.pkg.dev/project/repo/rally-club-api
index_digest=sha256:45b17f961d4eeaee1ea240d5be2f67f16318e40ea91821917f3508a146522a53
amd64_digest=sha256:ef7b184bd03b4511246d067266cab3e06e5c1eabdfa86237675c8c40ce729d16
attestation_digest=sha256:9bf2fac920b6c6650a5f7e6d6ec924d331f25a88bc89efcc6883b8f49d5352a6
arm64_digest=sha256:1111111111111111111111111111111111111111111111111111111111111111
other_digest=sha256:2222222222222222222222222222222222222222222222222222222222222222

# The shape docker/build-push-action publishes: one image and its attestation.
# Digests are the ones the first release with a named revision reported.
index=$(cat <<JSON
{
  "schemaVersion": 2,
  "mediaType": "application/vnd.oci.image.index.v1+json",
  "manifests": [
    {"mediaType": "application/vnd.oci.image.manifest.v1+json", "digest": "$amd64_digest",
     "platform": {"architecture": "amd64", "os": "linux"}},
    {"mediaType": "application/vnd.oci.image.manifest.v1+json", "digest": "$arm64_digest",
     "platform": {"architecture": "arm64", "os": "linux"}},
    {"mediaType": "application/vnd.oci.image.manifest.v1+json", "digest": "$attestation_digest",
     "annotations": {"vnd.docker.reference.type": "attestation-manifest"},
     "platform": {"architecture": "unknown", "os": "unknown"}}
  ]
}
JSON
)

accepted=$(accepted_image_digests "$index_digest" <<<"$index")
expected=$(printf '%s\n' "$index_digest" "$amd64_digest" | sort)
[ "$(sort <<<"$accepted")" = "$expected" ] ||
  fail "index: accepted digests were: $accepted"

# Cloud Run reports the platform image; the published index digest also passes.
image_reference_accepted "$repo@$amd64_digest" "$repo" "$accepted" ||
  fail "the linux/amd64 image of the published index was refused"
image_reference_accepted "$repo@$index_digest" "$repo" "$accepted" ||
  fail "the published digest itself was refused"

# Nothing else in or outside the index passes.
expect_failure image_reference_accepted "$repo@$attestation_digest" "$repo" "$accepted"
expect_failure image_reference_accepted "$repo@$arm64_digest" "$repo" "$accepted"
expect_failure image_reference_accepted "$repo@$other_digest" "$repo" "$accepted"

# The right digest in another repository, a tag, or no reference does not pass.
expect_failure image_reference_accepted "$repo-pr-1@$amd64_digest" "$repo" "$accepted"
expect_failure image_reference_accepted "other.pkg.dev/x/y/z@$amd64_digest" "$repo" "$accepted"
expect_failure image_reference_accepted "$repo:latest" "$repo" "$accepted"
expect_failure image_reference_accepted "$repo@sha256:ef7b" "$repo" "$accepted"
expect_failure image_reference_accepted "" "$repo" "$accepted"
expect_failure image_reference_accepted "$repo@$amd64_digest" "$repo" ""

# A plain image manifest (no attestation) accepts only the published digest.
plain='{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","config":{"digest":"sha256:c0"},"layers":[]}'
accepted_plain=$(accepted_image_digests "$amd64_digest" <<<"$plain")
[ "$accepted_plain" = "$amd64_digest" ] ||
  fail "plain manifest: accepted digests were: $accepted_plain"

# A registry error or empty reply is a failure, not an empty acceptance list.
expect_failure accepted_image_digests "$index_digest" <<<'' 2>/dev/null
expect_failure accepted_image_digests "$index_digest" <<<'"unauthorized"' 2>/dev/null
expect_failure accepted_image_digests "$index_digest" <<<'not json' 2>/dev/null

echo "revision image tests passed"

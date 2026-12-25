#!/usr/bin/env bash
# Helpers for checking that a Cloud Run revision runs the image a release built.
#
# Sourced by deploy.yml. The build job publishes an OCI image index (the
# linux/amd64 image plus a build attestation), and its digest is what the deploy
# job receives. Cloud Run does not keep that digest: it resolves the index to the
# image for its own platform and records that image's digest on the revision, in
# both spec.containers[0].image and status.imageDigest. Comparing the revision
# with the index digest alone therefore fails on every release.
#
# Deliberately sets no shell options: this file is sourced, so anything set here
# would leak into the rest of the step that sourced it.

# The platform Cloud Run runs. The build job builds for exactly this platform.
REVISION_IMAGE_OS=linux
REVISION_IMAGE_ARCH=amd64

# accepted_image_digests reads the raw registry manifest of the published image
# on stdin (`docker buildx imagetools inspect --raw IMAGE@DIGEST`) and prints
# every digest a revision of that image may legitimately report, one per line:
# the published digest itself, and, when the published object is an index, the
# digest of its linux/amd64 image. Attestation entries carry platform
# unknown/unknown and are never accepted.
#
# Fails when stdin is empty or not a JSON object, so a registry error cannot be
# read as "a plain image with nothing more to accept".
accepted_image_digests() {
  local published=$1 digests
  digests=$(jq -r --arg published "$published" \
    --arg os "$REVISION_IMAGE_OS" --arg arch "$REVISION_IMAGE_ARCH" '
    if type != "object" then error("manifest is not a JSON object") else . end
    | [$published]
      + [(.manifests // [])[]
         | select(.platform.os == $os and .platform.architecture == $arch)
         | .digest]
    | unique[]') || return 1
  # jq prints nothing and succeeds on empty input.
  [ -n "$digests" ] || return 1
  printf '%s\n' "$digests"
}

# image_reference_accepted succeeds when REFERENCE is REPOSITORY@DIGEST with
# DIGEST one of the newline-separated ACCEPTED digests.
#
#   image_reference_accepted REFERENCE REPOSITORY ACCEPTED
image_reference_accepted() {
  local reference=$1 repository=$2 accepted=$3 digest
  [[ "$reference" == "${repository}@"* ]] || return 1
  digest=${reference#"${repository}@"}
  [[ "$digest" =~ ^sha256:[0-9a-f]{64}$ ]] || return 1
  grep -qxF -- "$digest" <<<"$accepted"
}

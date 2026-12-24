#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/../.."
source .github/scripts/hosting-channels.sh
source .github/scripts/preview-cleanup.sh

expect_failure() {
  if "$@" >/dev/null; then
    echo "Expected failure: $*" >&2
    exit 1
  fi
}

NEON_API_KEY=test
NEON_PROJECT_ID=test
curl() {
  [[ -z "$neon_error" ]] || return 22
  for arg in "$@"; do
    if [[ "$arg" == "cursor=test cursor" ]]; then
      echo "$neon_next"
      return
    fi
  done
  echo "$neon_page"
}
neon_error=""
neon_page='{"branches":[{"name":"pr-123"}]}'
verify_neon_branch_absent pr-12
neon_page='{"branches":[{"name":"pr-12"}]}'
expect_failure verify_neon_branch_absent pr-12
neon_page='{"branches":[],"pagination":{"next":"test cursor"}}'
neon_next='{"branches":[{"name":"pr-12"}]}'
expect_failure verify_neon_branch_absent pr-12
neon_next='{"branches":[]}'
verify_neon_branch_absent pr-12
neon_page='{}'
expect_failure verify_neon_branch_absent pr-12
neon_error=yes
expect_failure verify_neon_branch_absent pr-12

BACKEND_SERVICE_NAME=test
GCP_PROJECT_ID=test
GCP_REGION=test
gcloud() {
  [[ -z "$cloud_run_error" ]] || return 1
  echo "$cloud_run_json"
}
cloud_run_error=""
cloud_run_json='{"kind":"Service","spec":{"traffic":[{"tag":"pr-123"}]},"status":{}}'
verify_cloud_run_tag_absent pr-12
cloud_run_json='{"kind":"Service","spec":{},"status":{"traffic":[{"tag":"pr-12"}]}}'
expect_failure verify_cloud_run_tag_absent pr-12
cloud_run_json='{}'
expect_failure verify_cloud_run_tag_absent pr-12
cloud_run_error=yes
expect_failure verify_cloud_run_tag_absent pr-12

GITHUB_STEP_SUMMARY=$(mktemp)
trap 'rm -f "$GITHUB_STEP_SUMMARY"' EXIT
list_channels() { printf '%s\n' live pr1-open pr2-closed pr3-merged pr4-unknown pr5-error; }
gh() {
  case "$3" in
    1) echo OPEN ;;
    2) echo CLOSED ;;
    3) echo MERGED ;;
    4) echo UNKNOWN ;;
    5) return 1 ;;
  esac
}
deleted=""
delete_channel() { deleted+=" $1"; }
DRY_RUN=true
sweep_closed_hosting_channels
[[ -z "$deleted" ]]
DRY_RUN=false
sweep_closed_hosting_channels
[[ "$deleted" == " pr2-closed pr3-merged" ]]
# Per-PR preview services. The mock answers by subcommand and logs every call;
# it is exported so the conflict-retry script, a child process, uses it too.
BACKEND_SERVICE_NAME=rally-club-api
gcloud_log=$(mktemp)
trap 'rm -f "$GITHUB_STEP_SUMMARY" "$gcloud_log"' EXIT
gcloud() {
  echo "$*" >> "$gcloud_log"
  case "$*" in
    *'services describe rally-club-api-pr-'*)
      case "$preview_service" in
        exists) echo '{}' ;;
        # The real Cloud Run wording for a missing service has no NOT_FOUND in it.
        absent) echo "ERROR: (gcloud.run.services.describe) Cannot find service [$4]" >&2; return 1 ;;
        *) echo 'ERROR: (gcloud.run.services.describe) PERMISSION_DENIED' >&2; return 1 ;;
      esac ;;
    *'services describe rally-club-api '*)
      [[ -z "$cloud_run_error" ]] || return 1
      echo "$cloud_run_json" ;;
    *'services list'*)
      [[ -z "$cloud_run_error" ]] || return 1
      printf '%s\n' rally-club-api rally-notifications-pr-2 rally-club-api-pr-1 \
        rally-club-api-pr-2 rally-club-api-pr-3 rally-club-api-pr-4 rally-club-api-pr-5 ;;
    *'services delete'*|*'update-traffic'*) [[ -z "$write_error" ]] || return 1 ;;
    *) echo "Unexpected gcloud call: $*" >&2; return 1 ;;
  esac
}
export -f gcloud
export gcloud_log write_error=""
cloud_run_error=""

is_preview_service_name rally-club-api-pr-12
expect_failure is_preview_service_name rally-club-api
expect_failure is_preview_service_name rally-club-api-pr-
expect_failure is_preview_service_name rally-club-api-pr-12-x
expect_failure is_preview_service_name rally-notifications-pr-12
BACKEND_SERVICE_NAME=rally-club-api-pr-12
expect_failure is_preview_service_name rally-club-api-pr-12
BACKEND_SERVICE_NAME=rally-club-api

# The production service is refused before any gcloud call.
: > "$gcloud_log"
expect_failure delete_preview_service rally-club-api
expect_failure verify_preview_service_absent rally-club-api
[[ ! -s "$gcloud_log" ]]

preview_service=exists
delete_preview_service rally-club-api-pr-12 >/dev/null
grep -q 'services delete rally-club-api-pr-12 ' "$gcloud_log"
expect_failure verify_preview_service_absent rally-club-api-pr-12
write_error=yes
expect_failure delete_preview_service rally-club-api-pr-12
write_error=""
: > "$gcloud_log"
preview_service=absent
delete_preview_service rally-club-api-pr-12 >/dev/null
! grep -q 'services delete' "$gcloud_log"
verify_preview_service_absent rally-club-api-pr-12
# A lookup that fails for another reason is neither deleted nor verified.
preview_service=denied
expect_failure delete_preview_service rally-club-api-pr-12 2>/dev/null
expect_failure verify_preview_service_absent rally-club-api-pr-12 2>/dev/null
! grep -q 'services delete' "$gcloud_log"

# The legacy tag is removed only when present; no tag means no write to production.
: > "$gcloud_log"
cloud_run_json='{"kind":"Service","spec":{"traffic":[{"tag":"pr-123"}]},"status":{}}'
remove_legacy_cloud_run_tag pr-12 >/dev/null
! grep -q 'update-traffic' "$gcloud_log"
cloud_run_json='{"kind":"Service","spec":{},"status":{"traffic":[{"tag":"pr-12"}]}}'
remove_legacy_cloud_run_tag pr-12 >/dev/null
grep -q 'update-traffic rally-club-api .*--remove-tags pr-12$' "$gcloud_log"
export write_error=yes
expect_failure remove_legacy_cloud_run_tag pr-12
export write_error=""
: > "$gcloud_log"
cloud_run_error=yes
expect_failure remove_legacy_cloud_run_tag pr-12
! grep -q 'update-traffic' "$gcloud_log"
cloud_run_error=""

# The service sweep deletes only for PRs that GitHub reports closed or merged.
: > "$gcloud_log"
DRY_RUN=true
sweep_closed_preview_services >/dev/null
! grep -q 'services delete' "$gcloud_log"
DRY_RUN=false
sweep_closed_preview_services >/dev/null
[[ "$(grep -c 'services delete' "$gcloud_log")" == 2 ]]
grep -q 'services delete rally-club-api-pr-2 ' "$gcloud_log"
grep -q 'services delete rally-club-api-pr-3 ' "$gcloud_log"
cloud_run_error=yes
expect_failure sweep_closed_preview_services
echo "Preview cleanup tests passed."

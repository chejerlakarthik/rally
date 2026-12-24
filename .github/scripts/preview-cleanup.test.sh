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
echo "Preview cleanup tests passed."

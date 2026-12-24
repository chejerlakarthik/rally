#!/usr/bin/env bash
# Sourced by the workflow and its tests.

verify_neon_branch_absent() {
  local branch="$1" cursor="" next page
  local -a query=(--data-urlencode "search=$branch")
  while true; do
    if ! page=$(curl --fail --silent --show-error --retry 2 --max-time 15 \
      --header "Authorization: Bearer ${NEON_API_KEY:?}" \
      --get "${query[@]}" \
      "https://console.neon.tech/api/v2/projects/${NEON_PROJECT_ID:?}/branches"); then
      echo "::error::Could not verify Neon branch $branch"
      return 1
    fi
    if ! jq -e --arg branch "$branch" '
      (.branches | type == "array") and
      all(.branches[]; (.name | type == "string") and .name != $branch)
    ' <<< "$page" >/dev/null; then
      echo "::error::Neon branch $branch is still present or the branch list is invalid"
      return 1
    fi
    next=$(jq -r '(.pagination.next // "") | if type == "string" then . else error("Invalid cursor") end' <<< "$page") || return 1
    [[ -n "$next" ]] || return 0
    if [[ "$next" == "$cursor" ]]; then
      echo "::error::Neon returned a repeated pagination cursor"
      return 1
    fi
    cursor="$next"
    query=(--data-urlencode "search=$branch" --data-urlencode "cursor=$cursor")
  done
}

verify_cloud_run_tag_absent() {
  local tag="$1" service
  if ! service=$(gcloud run services describe "$BACKEND_SERVICE_NAME" \
    --project "$GCP_PROJECT_ID" --region "$GCP_REGION" --format=json); then
    echo "::error::Could not verify Cloud Run tag $tag"
    return 1
  fi
  if ! jq -e --arg tag "$tag" '
    .kind == "Service" and (.spec | type == "object") and
    (.status | type == "object") and
    ((.spec.traffic // []) | type == "array") and
    ((.status.traffic // []) | type == "array") and
    all((.spec.traffic // [])[], (.status.traffic // [])[]; .tag != $tag)
  ' <<< "$service" >/dev/null; then
    echo "::error::Cloud Run tag $tag is still attached or the service response is invalid"
    return 1
  fi
}

sweep_closed_hosting_channels() {
  local channels channel pr state swept=0
  channels=$(list_channels) || return 1

  for channel in $channels; do
    pr=$(pr_number_for_channel "$channel") || continue
    state=$(gh pr view "$pr" --json state -q .state) || state=UNKNOWN
    case "$state" in
      CLOSED|MERGED)
        swept=$((swept + 1))
        if [[ "$DRY_RUN" == "true" ]]; then
          echo "[dry run] would delete $channel (PR #$pr is $state)"
        else
          echo "Deleting $channel (PR #$pr is $state)"
          delete_channel "$channel" || return 1
        fi
        ;;
      OPEN) echo "Keeping $channel: PR #$pr is still open" ;;
      *) echo "::warning::Skipping $channel because PR #$pr state could not be verified" ;;
    esac
  done

  echo "${swept} channel(s) matched." >> "$GITHUB_STEP_SUMMARY"
}

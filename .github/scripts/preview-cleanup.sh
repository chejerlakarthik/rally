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

# A failed describe proves absence only when it says the service is missing.
# Cloud Run words that "Cannot find service [name]"; NOT_FOUND is accepted too.
# A permission or network failure matches neither and is not absence.
cloud_run_service_missing() { grep -qE 'NOT_FOUND|Cannot find service' "$1"; }

# Each PR's preview backend is a Cloud Run service of its own. These functions
# delete services, so the name must be a per-PR name and never production's.
is_preview_service_name() {
  [[ "$1" =~ ^rally-club-api-pr-[0-9]+$ && "$1" != "${BACKEND_SERVICE_NAME:-}" ]]
}

delete_preview_service() {
  local service="$1" diagnostic
  if ! is_preview_service_name "$service"; then
    echo "::error::Refusing to delete '$service': not a per-PR preview service name"
    return 1
  fi
  diagnostic=$(mktemp)
  if gcloud run services describe "$service" \
    --project "$GCP_PROJECT_ID" --region "$GCP_REGION" >/dev/null 2>"$diagnostic"; then
    rm -f "$diagnostic"
    echo "Deleting Cloud Run service $service"
    gcloud run services delete "$service" \
      --project "$GCP_PROJECT_ID" --region "$GCP_REGION" --quiet || return 1
  elif cloud_run_service_missing "$diagnostic"; then
    rm -f "$diagnostic"
    echo "Cloud Run service $service does not exist; nothing to delete."
  else
    cat "$diagnostic" >&2
    rm -f "$diagnostic"
    return 1
  fi
}

verify_preview_service_absent() {
  local service="$1" diagnostic
  if ! is_preview_service_name "$service"; then
    echo "::error::'$service' is not a per-PR preview service name"
    return 1
  fi
  diagnostic=$(mktemp)
  if gcloud run services describe "$service" \
    --project "$GCP_PROJECT_ID" --region "$GCP_REGION" >/dev/null 2>"$diagnostic"; then
    rm -f "$diagnostic"
    echo "::error::Cloud Run service $service still exists"
    return 1
  elif ! cloud_run_service_missing "$diagnostic"; then
    echo "::error::Could not verify Cloud Run service $service is gone"
    cat "$diagnostic" >&2
    rm -f "$diagnostic"
    return 1
  fi
  rm -f "$diagnostic"
}

# Transitional. A preview deployed before previews had their own services holds
# a pr-N tag on the production service. The tag is removed only when present,
# so closing any other PR writes nothing to production. Removing a tag changes
# no traffic share.
remove_legacy_cloud_run_tag() {
  local tag="$1" service
  # Read first, on its own: a failed describe must not look like "no such tag".
  if ! service=$(gcloud run services describe "$BACKEND_SERVICE_NAME" \
    --project "$GCP_PROJECT_ID" --region "$GCP_REGION" --format=json); then
    echo "::error::Could not read $BACKEND_SERVICE_NAME to look for legacy tag $tag"
    return 1
  fi
  if jq -e --arg tag "$tag" '
    any((.spec.traffic // [])[], (.status.traffic // [])[]; .tag == $tag)
  ' <<< "$service" >/dev/null; then
    echo "Removing legacy tag $tag from $BACKEND_SERVICE_NAME"
    .github/scripts/gcloud-retry-on-conflict.sh \
      gcloud run services update-traffic "$BACKEND_SERVICE_NAME" \
      --project "$GCP_PROJECT_ID" --region "$GCP_REGION" --remove-tags "$tag" || return 1
  else
    echo "No legacy tag $tag on $BACKEND_SERVICE_NAME."
  fi
}

# Deletes on positive evidence only: a service stays unless GitHub reports its
# PR as closed or merged. Production and the notification workers never match.
sweep_closed_preview_services() {
  local services service pr state swept=0
  services=$(gcloud run services list --project "$GCP_PROJECT_ID" \
    --region "$GCP_REGION" --format='value(metadata.name)') || {
    echo "::error::Could not list Cloud Run services"
    return 1
  }

  for service in $services; do
    is_preview_service_name "$service" || continue
    pr="${service##*-}"
    state=$(gh pr view "$pr" --json state -q .state) || state=UNKNOWN
    case "$state" in
      CLOSED|MERGED)
        swept=$((swept + 1))
        if [[ "$DRY_RUN" == "true" ]]; then
          echo "[dry run] would delete $service (PR #$pr is $state)"
        else
          echo "Deleting $service (PR #$pr is $state)"
          gcloud run services delete "$service" \
            --project "$GCP_PROJECT_ID" --region "$GCP_REGION" --quiet || return 1
        fi
        ;;
      OPEN) echo "Keeping $service: PR #$pr is still open" ;;
      *) echo "::warning::Skipping $service because PR #$pr state could not be verified" ;;
    esac
  done

  echo "${swept} preview service(s) matched." >> "$GITHUB_STEP_SUMMARY"
}

#!/usr/bin/env bash
# The clock wakes us up. Only a fresh read of main and CI can start a release.
set -euo pipefail
export LC_ALL=C
readonly repo=devantler-tech/business-site
[[ "$GITHUB_REPOSITORY" == "$repo" && "$GITHUB_REF" == refs/heads/main ]]
[[ "$GITHUB_SHA" =~ ^[0-9a-f]{40}$ && "$(git rev-parse HEAD)" == "$GITHUB_SHA" ]]

# A skipped poll has no output. The next one reads the whole outstanding range.
defer() {
  echo "Release deferred: $1"
  # A manual caller has no conditional release job. Never let a stale request through.
  [[ "$GITHUB_EVENT_NAME" == schedule ]] && exit 0
  exit 1
}

check_production_reservation() {
  local state
  # This is a public issue. Read it without the website job's token.
  state="$(curl --silent --show-error --fail --max-time 10 \
    --header 'Accept: application/vnd.github+json' \
    --header 'Cache-Control: no-cache' \
    https://api.github.com/repos/devantler-tech/platform/issues/9008 |
    jq -er 'select(.number == 9008 and (has("pull_request") | not)) | .state')" ||
    defer 'production reservation is unreadable'
  case "$state" in
  closed) ;;
  open) defer 'production is reserved' ;;
  *) defer 'production reservation is unreadable' ;;
  esac
}

case "$GITHUB_EVENT_NAME/$1" in
schedule/select | schedule/confirm)
  [[ "${RUNTIME_AUTO_RELEASE_ENABLED:-}" == true && "${RUNTIME_RELEASE_PAUSED:-false}" == false &&
    "${RUNTIME_PUBLICATION_ENABLED:-}" == true ]] || defer 'off or paused'
  if [[ "$1" == select ]]; then check_production_reservation; fi
  ;;
workflow_dispatch/confirm) ;;
*) exit 1 ;;
esac

# A queued schedule may already be stale.
main="$(gh api "repos/$repo/git/ref/heads/main" --jq .object.sha)"
if [[ "$main" != "$GITHUB_SHA" ]]; then
  # Only an already admitted automatic release may finish across a fast-forward.
  [[ "$1" == confirm && "$GITHUB_EVENT_NAME" == schedule && "$main" =~ ^[0-9a-f]{40}$ ]] ||
    defer 'main moved'
  gh api "repos/$repo/compare/$GITHUB_SHA...$main" |
    jq -e --arg sha "$GITHUB_SHA" '.status=="ahead" and .merge_base_commit.sha==$sha' >/dev/null ||
    defer 'main no longer contains the admitted commit'
fi

if [[ "$1" == confirm ]]; then
  # Recheck after signature verification. A rerun needs new admission.
  [[ "$ORIGINAL_CI_RUN_ID" =~ ^[1-9][0-9]{0,14}$ && "$ORIGINAL_CI_RUN_ATTEMPT" =~ ^[1-9][0-9]{0,5}$ ]]
  gh api "repos/$repo/actions/runs/$ORIGINAL_CI_RUN_ID" |
    jq -e --arg sha "$GITHUB_SHA" --argjson id "$ORIGINAL_CI_RUN_ID" --argjson attempt "$ORIGINAL_CI_RUN_ATTEMPT" '
      .id==$id and .head_sha==$sha and .run_attempt==$attempt and .status=="completed" and .conclusion=="success"
    ' >/dev/null
  if [[ "$GITHUB_EVENT_NAME" == schedule ]]; then check_production_reservation; fi
  echo "confirmed-attempt=${GITHUB_RUN_ATTEMPT:?}" >>"$GITHUB_OUTPUT"
  exit 0
fi

# The latest commit might only change docs. Check all subjects since the last
# reachable stable version, ignoring preview tags and commit bodies.
previous="$(git tag --merged HEAD --sort=-version:refname |
  awk '/^v[0-9]+\.[0-9]+\.[0-9]+$/' | sed -n '1p')"
subjects="$(git log --format=%s "${previous:+$previous..}HEAD")"
grep -E '^(feat|fix)(\([^)]+\))?!?: .+' <<<"$subjects" >/dev/null || defer 'no new feat or fix'

# Never filter for success on the server. An older success cannot stand in for
# a failed or cancelled run. Admission independently checks this numeric hint.
path="actions/workflows/ci.yaml/runs?branch=main&event=push&head_sha=$GITHUB_SHA&per_page=1"
run="$(gh api "repos/$repo/$path" | jq -r '
  .workflow_runs[0] | select(.status=="completed" and .conclusion=="success") | .id')"
[[ -n "$run" ]] || defer 'waiting for successful main CI'
[[ "$run" =~ ^[1-9][0-9]{0,14}$ ]]
echo "ci-run-id=$run" >>"$GITHUB_OUTPUT"

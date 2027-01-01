#!/usr/bin/env bash
# The clock wakes us up. Only a fresh read of main and CI can start a release.
# cspell:words filesize
set -euo pipefail
export LC_ALL=C
readonly repo=devantler-tech/business-site
readonly platform_api=https://api.github.com/repos/devantler-tech/platform
[[ "$GITHUB_REPOSITORY" == "$repo" && "$GITHUB_REF" == refs/heads/main ]]
[[ "$GITHUB_SHA" =~ ^[0-9a-f]{40}$ && "$(git rev-parse HEAD)" == "$GITHUB_SHA" ]]

# A skipped poll has no release output. The next one reads the whole outstanding range.
defer() {
  echo "Release deferred: $1"
  # A manual caller has no conditional release job. Never let a stale request through.
  [[ "$GITHUB_EVENT_NAME" == schedule ]] && exit 0
  exit 1
}

report_main_ci_wait() {
  local response="${1:-}" result=Unreadable status run
  [[ -n "${GITHUB_STEP_SUMMARY:-}" ]] || return 0
  if [[ -n "$response" ]]; then
    result="$(jq -ser --arg sha "$GITHUB_SHA" '
      select(length==1) | .[0] | .workflow_runs | select(type=="array")
      | if length==0 then "Missing"
        else .[0]
          | select(.head_sha==$sha and .head_branch=="main" and .event=="push" and .path==".github/workflows/ci.yaml")
          | ((.id|numbers|tostring|select(test("^[1-9][0-9]{0,14}$"))) // "") as $id
          | if .status=="completed" and .conclusion=="failure" then "Failed"
            elif .status=="completed" and .conclusion=="cancelled" then "Cancelled"
            elif .status=="completed" and (.conclusion|IN("timed_out","startup_failure","action_required","skipped","neutral","stale"))
              then "Completed without success"
            elif .status=="in_progress" then "Running"
            elif (.status|IN("requested","waiting","pending","queued")) then "Pending"
            else "Unreadable" end
          | [., $id] | @tsv
        end' "$response" 2>/dev/null)" || result=Unreadable
  fi
  IFS=$'\t' read -r status run <<<"$result"
  {
    printf '## Release deferred on main CI\n\n- Source commit %s\n- Main CI status **%s**\n' "$GITHUB_SHA" "$status"
    if [[ -n "$run" ]]; then
      printf -- '- [View CI run %s](https://github.com/%s/actions/runs/%s)\n' "$run" "$repo" "$run"
    fi
    printf '\n'
  } >>"$GITHUB_STEP_SUMMARY" || echo 'Could not write the main CI summary.' >&2
}

read_platform() {
  # Public REST reads do not need the website job's token.
  curl --silent --show-error --fail --max-time 10 --max-filesize 4194304 \
    --header 'Accept: application/vnd.github+json' \
    --header 'Cache-Control: no-cache' \
    "$platform_api/$1"
}

production_wait() {
  if [[ "$GITHUB_EVENT_NAME" == workflow_dispatch && "${RELEASE_MODE:-}" == dry-run ]]; then
    echo "Release would wait: $1"
    return
  fi
  defer "$1"
}

report_platform_wait() {
  local ci_run_id="$1" entry tip
  [[ -n "$ci_run_id" && "${RUNTIME_RELEASE_WAIT_SIGNAL_ENABLED:-}" == true ]] || return 0

  # A release that could not start anyway must not ask Platform for a turn.
  local policy=.github/runtime-publication
  if entry="$(git ls-tree "$GITHUB_SHA" -- "$policy")" &&
    [[ "$entry" == '100644 blob '* ]] &&
    git cat-file blob "$GITHUB_SHA:$policy" | cmp -s - <(printf 'enabled\n') &&
    gh api "repos/$repo/actions/runs/$ci_run_id" |
    jq -se --arg sha "$GITHUB_SHA" --argjson id "$ci_run_id" '
        length==1 and (.[0] | .id==$id and .head_sha==$sha and .head_branch=="main" and
          .event=="push" and .path==".github/workflows/ci.yaml" and
          .status=="completed" and .conclusion=="success")
      ' >/dev/null &&
    gh api "repos/$repo/commits/$GITHUB_SHA" |
    jq -se --arg sha "$GITHUB_SHA" '
        length==1 and (.[0] | .sha==$sha and .commit.verification.verified==true)
      ' >/dev/null &&
    tip="$(gh api "repos/$repo/git/ref/heads/main" --jq .object.sha)" &&
    [[ "$tip" == "$GITHUB_SHA" ]]; then
    echo 'waiting-on-platform=true' >>"$GITHUB_OUTPUT"
  fi
}

check_production_lane() {
  local state size status busy ci_run_id="${1:-}"
  if ! state="$(read_platform issues/9008 | jq -ser '
    select(length==1) | .[0] | select(.number==9008 and (has("pull_request")|not)) | .state
    | select(.=="open" or .=="closed")')"; then
    production_wait 'production reservation is unreadable'
    return
  fi
  if [[ "$state" == open ]]; then
    production_wait 'production is reserved'
    return
  fi

  # The queue can contain an entry before its deployment run has started.
  if ! size="$(gh api graphql --hostname github.com -f query='
    {repository(owner:"devantler-tech",name:"platform"){mergeQueue(branch:"main"){entries(first:1){totalCount}}}}
    ' | jq -ser 'select(length==1) | .[0] | select((.errors // [])==[])
    | .data.repository.mergeQueue.entries.totalCount
    | select(type=="number" and .>=0 and floor==.)')"; then
    production_wait 'Platform merge queue is unreadable'
    return
  fi
  if [[ "$size" != 0 ]]; then
    report_platform_wait "$ci_run_id"
    production_wait 'Platform merge queue is occupied'
    return
  fi

  # A deploy or heal can outlive the queue entry that started it. The standalone
  # deploy and recovery workflows also take production turns outside the queue.
  for status in queued in_progress requested waiting pending; do
    if ! busy="$(read_platform "actions/runs?status=$status&per_page=100" | jq -ser --arg status "$status" '
      select(length==1) | .[0]
      | select((.workflow_runs|type)=="array" and .total_count==(.workflow_runs|length)
        and all(.workflow_runs[]; .status==$status and (.path|type)=="string" and (.event|type)=="string"))
      | any(.workflow_runs[];
          (.path==".github/workflows/ci.yaml" and .event=="merge_group") or
          (.path==".github/workflows/validate-main.yaml" and .event=="push") or
          (.path|IN(".github/workflows/cd.yaml", ".github/workflows/restore-stranded-prod.yaml", ".github/workflows/dr-rebuild.yaml")))
      | tostring')"; then
      production_wait 'Platform deployment status is unreadable'
      return
    fi
    if [[ "$busy" == true ]]; then
      report_platform_wait "$ci_run_id"
      production_wait 'Platform deployment or recovery is active'
      return
    fi
  done
  echo 'Production lane is clear.'
}

case "$GITHUB_EVENT_NAME/$1" in
schedule/select | schedule/confirm)
  [[ "${RUNTIME_AUTO_RELEASE_ENABLED:-}" == true && "${RUNTIME_RELEASE_PAUSED:-false}" == false &&
    "${RUNTIME_PUBLICATION_ENABLED:-}" == true ]] || defer 'off or paused'
  ;;
workflow_dispatch/lane | workflow_dispatch/confirm)
  [[ "${RELEASE_MODE:-}" == release || "${RELEASE_MODE:-}" == dry-run ]]
  ;;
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

if [[ "$1" == lane ]]; then
  check_production_lane
  exit 0
fi

if [[ "$1" == confirm ]]; then
  # Recheck after signature verification. A rerun needs new admission.
  [[ "$ORIGINAL_CI_RUN_ID" =~ ^[1-9][0-9]{0,14}$ && "$ORIGINAL_CI_RUN_ATTEMPT" =~ ^[1-9][0-9]{0,5}$ ]]
  gh api "repos/$repo/actions/runs/$ORIGINAL_CI_RUN_ID" |
    jq -e --arg sha "$GITHUB_SHA" --argjson id "$ORIGINAL_CI_RUN_ID" --argjson attempt "$ORIGINAL_CI_RUN_ATTEMPT" '
      .id==$id and .head_sha==$sha and .run_attempt==$attempt and .status=="completed" and .conclusion=="success"
    ' >/dev/null
  check_production_lane
  if [[ "$GITHUB_EVENT_NAME" == workflow_dispatch && "$RELEASE_MODE" == dry-run ]]; then exit 0; fi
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
# Keep the response bytes for selection and the summary from the same API read.
response="$(mktemp)"
trap 'rm -f -- "$response"' EXIT
if ! run="$(gh api "repos/$repo/$path" | tee "$response" | jq -r '
  .workflow_runs[0] | select(.status=="completed" and .conclusion=="success") | .id')"; then
  report_main_ci_wait
  echo 'Release blocked because main CI is unreadable.' >&2
  exit 1
fi
if [[ -z "$run" ]]; then
  report_main_ci_wait "$response"
  defer 'waiting for successful main CI'
fi
[[ "$run" =~ ^[1-9][0-9]{0,14}$ ]] || {
  report_main_ci_wait
  exit 1
}
check_production_lane "$run"
echo "ci-run-id=$run" >>"$GITHUB_OUTPUT"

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

# Runs the filter on a run list. While GitHub starts a run, its count and its
# list can differ for a moment, so read an unclear list twice more.
read_runs() {
  local turn="$1" filter="$2" try answer
  shift 2
  for try in 1 2 3; do
    ((try == 1)) || sleep 3
    if answer="$("$@" | jq -ser --arg turn "$turn" "$filter")"; then
      echo "$answer"
      return
    fi
  done
  return 1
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
  local state size turn event busy filter ci_run_id="${1:-}"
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
  # Ask only for the workflows that take a turn, and for their newest 100 runs (at
  # least two days of turns, so a run that was started again is seen too) in any
  # state. Active runs of all workflows, listed by state, change while a pull
  # request starts its checks, and then GitHub's count and list disagree.
  # shellcheck disable=SC2016 # $turn, $workflow and $event belong to jq
  filter='
      ($turn|split(":")) as [$workflow,$event]
      | select(length==1) | .[0]
      | select((.workflow_runs|type)=="array" and (.total_count|type)=="number"
        and (.workflow_runs|length)==([.total_count,100]|min)
        and all(.workflow_runs[]; .path==".github/workflows/"+$workflow and (.status|type)=="string"
          and ($event=="" or .event==$event)))
      | any(.workflow_runs[]; .status!="completed")
      | tostring'
  for turn in ci.yaml:merge_group validate-main.yaml:push cd.yaml: restore-stranded-prod.yaml: dr-rebuild.yaml:; do
    event="${turn#*:}"
    if ! busy="$(read_runs "$turn" "$filter" \
      read_platform "actions/workflows/${turn%%:*}/runs?per_page=100${event:+&event=$event}")"; then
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

# Main may move on, but it must still contain the commit this run started on.
require_on_main() {
  local main
  main="$(gh api "repos/$repo/git/ref/heads/main" --jq .object.sha)"
  [[ "$main" != "$GITHUB_SHA" ]] || return 0
  # Only an already admitted automatic release, or one that waited for its own
  # CI, may finish across a fast-forward. A queued schedule may be stale.
  [[ "$1" == may-have-moved && "$GITHUB_EVENT_NAME" == schedule && "$main" =~ ^[0-9a-f]{40}$ ]] ||
    defer 'main moved'
  gh api "repos/$repo/compare/$GITHUB_SHA...$main" |
    jq -e --arg sha "$GITHUB_SHA" '.status=="ahead" and .merge_base_commit.sha==$sha' >/dev/null ||
    defer 'main no longer contains the admitted commit'
}

# Releases and the publisher share one queue. A run that only waits for CI must
# never hold up a version that is ready, or a person who starts a release.
give_way() {
  local busy
  busy="$(read_runs '' '
      select(length==1) | .[0]
      | select((.workflow_runs|type)=="array" and .total_count==(.workflow_runs|length))
      | any(.workflow_runs[];
          .path|IN(".github/workflows/publish-runtime.yaml", ".github/workflows/release-runtime.yaml"))
      | tostring' gh api "repos/$repo/actions/runs?status=pending&per_page=100")" ||
    defer 'the list of waiting release steps is unreadable'
  [[ "$busy" == false ]] || defer 'another release step is waiting for its turn'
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

if [[ "$1" == confirm ]]; then require_on_main may-have-moved; else require_on_main must-be-newest; fi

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
# Keep only the latest response, preserving its bytes for the selector and summary.
response="$(mktemp)"
trap 'rm -f -- "$response"' EXIT
# Every merge starts a new CI run. Starting over with each of them would keep a
# tested version from visitors, so stay with this commit for up to 15 minutes.
for ((poll = 0; ; poll++)); do
  run="$(gh api "repos/$repo/$path" | tee "$response" | jq -r '
    .workflow_runs[0] |
    if .==null or .status!="completed" then "running"
    elif .conclusion=="success" then .id
    else "failed" end')" || {
    ci_read_status=$?
    report_main_ci_wait
    exit "$ci_read_status"
  }
  [[ "$run" == running ]] || break
  ((poll < 30)) || {
    report_main_ci_wait "$response"
    defer 'main CI takes too long'
  }
  give_way
  sleep 30
done
[[ "$run" != failed ]] || {
  report_main_ci_wait "$response"
  defer 'main CI did not pass'
}
[[ "$run" =~ ^[1-9][0-9]{0,14}$ ]] || {
  report_main_ci_wait
  exit 1
}
((poll == 0)) || require_on_main may-have-moved
check_production_lane "$run"
echo "ci-run-id=$run" >>"$GITHUB_OUTPUT"

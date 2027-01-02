#!/usr/bin/env bash
# Run the real selector against Git history and local API responses.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# The automatic caller must take the same read-only steps and use the same
# pinned release tool as the manual one. The manual release has an early lane check.
cd "$root/.github/workflows"
yq -o=json '.' release-runtime.yaml >"$work/manual"
yq -o=json '.' publish-runtime.yaml >"$work/publish"
yq -o=json '.' auto-release-runtime.yaml | jq -e --slurpfile manual "$work/manual" --slurpfile publish "$work/publish" '
  $manual[0] as $hand | .jobs.admit.steps as $s | $hand.jobs.admit.steps as $manual_steps |
  [.jobs.select.steps[] | select(.id=="select" or .name=="Website release waiting for Platform")] as $select_steps |
  (.on|keys)==["schedule"] and .permissions=={} and
  .concurrency==$hand.concurrency and .concurrency==$publish[0].concurrency and
  .concurrency.queue=="max" and .concurrency["cancel-in-progress"]==false and
  .jobs.select.permissions=={"contents":"read","actions":"read"} and
  (.jobs.select.if | contains("vars.RUNTIME_AUTO_RELEASE_ENABLED == \u0027true\u0027") and
    contains("vars.RUNTIME_RELEASE_PAUSED")) and
  ($select_steps|length)==2 and
  ($select_steps[0] | .id=="select" and .run=="bash scripts/runtime-release-start.sh select" and
    .env.RUNTIME_RELEASE_WAIT_SIGNAL_ENABLED=="${{ vars.RUNTIME_RELEASE_WAIT_SIGNAL_ENABLED }}") and
  $select_steps[1]=={
    name:"Website release waiting for Platform",
    if:"${{ steps.select.outputs.waiting-on-platform == \u0027true\u0027 }}",
    run:"echo \u0027The signed main commit passed CI and is waiting for Platform.\u0027"
  } and
  .jobs.select.outputs=={"ci-run-id":"${{ steps.select.outputs.ci-run-id }}"} and
  .jobs.admit.if=="${{ needs.select.outputs.ci-run-id != \u0027\u0027 }}" and
  .jobs.admit.needs=="select" and .jobs.admit.permissions==$hand.jobs.admit.permissions and
  $hand.jobs.admit.steps[-1].env.RELEASE_MODE=="${{ inputs.mode }}" and
  ($manual_steps[0].uses | startswith("actions/checkout@")) and
  ([$manual_steps[] | select(.id=="lane")]==[$manual_steps[1]]) and
  ($manual_steps[1] | .if=="inputs.mode == \u0027release\u0027" and
    .env=={"GH_TOKEN":"${{ github.token }}","RELEASE_MODE":"${{ inputs.mode }}"} and
    .run=="bash scripts/runtime-release-start.sh lane" and .["continue-on-error"]==null) and
  ($s[:-1] | map(del(.env.RELEASE_MODE,.env.EXPECTED_CI_RUN_ID))) ==
    ($manual_steps | map(select(.id!="lane") | del(.env.RELEASE_MODE,.env.RUNTIME_PUBLICATION_ENABLED))) and
  ($s[] | select(.id=="admit") | .env.EXPECTED_CI_RUN_ID=="${{ needs.select.outputs.ci-run-id }}") and
  $s[-1].run=="bash scripts/runtime-release-start.sh confirm" and
  .jobs.admit.outputs["confirmed-attempt"]=="${{ steps.confirm.outputs.confirmed-attempt }}" and
  .jobs.release.needs=="admit" and
  (.jobs.release.if | split(" ") | map(select(length>0)) | join(" ")) ==
    "needs.admit.outputs.confirmed-attempt == github.run_attempt && vars.RUNTIME_AUTO_RELEASE_ENABLED == \u0027true\u0027 && vars.RUNTIME_PUBLICATION_ENABLED == \u0027true\u0027 && (vars.RUNTIME_RELEASE_PAUSED == \u0027\u0027 || vars.RUNTIME_RELEASE_PAUSED == \u0027false\u0027)" and
  .jobs.release.permissions==$hand.jobs.release.permissions and .jobs.release.secrets==null and
  .jobs.release.uses==$hand.jobs.release.uses and .jobs.release.with==($hand.jobs.release.with|del(.["dry-run"]))
' >/dev/null

cd "$work"
git init -q
git config user.name Fixture
git config user.email check@example.invalid
git config commit.gpgsign false
export GITHUB_SHA GITHUB_REPOSITORY=devantler-tech/business-site GITHUB_REF=refs/heads/main
export GITHUB_EVENT_NAME=schedule GITHUB_RUN_ATTEMPT=3 GITHUB_OUTPUT="$work/output" RUNTIME_PUBLICATION_ENABLED=true
export RUNTIME_AUTO_RELEASE_ENABLED=true RUNTIME_RELEASE_PAUSED=false
unset RUNTIME_RELEASE_WAIT_SIGNAL_ENABLED GITHUB_STEP_SUMMARY
export ORIGINAL_CI_RUN_ID=47 ORIGINAL_CI_RUN_ATTEMPT=2
export RESERVATION_BODY='{"number":9008,"state":"closed"}' RESERVATION_REQUEST_FAIL=false
export QUEUE_BODY='{"data":{"repository":{"mergeQueue":{"entries":{"totalCount":0}}}}}'
occupied_queue='{"data":{"repository":{"mergeQueue":{"entries":{"totalCount":1}}}}}'
production_workflows=(ci.yaml validate-main.yaml cd.yaml restore-stranded-prod.yaml dr-rebuild.yaml)

# It is 03:30 in Copenhagen, in the middle of the nightly backup. No release waits for it.
# Only a case about unfinished CI may sleep.
cat >./date <<'CLOCK'
#!/usr/bin/env bash
echo 0330
CLOCK
cat >./sleep <<'WAIT'
#!/usr/bin/env bash
if [[ "${CI_MAY_WAIT:-false}" == true && "$*" == 30 ]]; then
  if [[ -n "${GITHUB_STEP_SUMMARY:-}" && "$(cat "$GITHUB_STEP_SUMMARY")" != "${CI_INITIAL_SUMMARY:-}" ]]; then
    echo 'A CI summary was written before polling ended.' >&2
    exit 1
  fi
  echo slept >>calls
  exit 0
fi
# The short pause before an unclear run list is read again.
if [[ "$*" == 3 ]]; then
  echo reread >>calls
  exit 0
fi
echo 'A release waited.' >&2
exit 1
WAIT
cat >gh <<'API'
#!/usr/bin/env bash
set -eu
[[ "$1" == api ]]
if [[ "$2" == graphql ]]; then
  echo 'merge queue' >>calls
  query=''
  for field in "$@"; do
    if [[ "$field" == query=* ]]; then query="${field#query=}"; fi
  done
  query="${query//[[:space:]]/}"
  expected='{repository(owner:"devantler-tech",name:"platform"){mergeQueue(branch:"main"){entries(first:1){totalCount}}}}'
  [[ "$query" == "$expected" || "$query" == "query$expected" ]]
  [[ "${QUEUE_REQUEST_FAIL:-false}" == false ]] || exit 1
  printf '%s\n' "$QUEUE_BODY"
  exit 0
fi
echo "$*" >>calls
[[ "$2" == "repos/$GITHUB_REPOSITORY/"* ]]
case "${2#repos/"$GITHUB_REPOSITORY"/}" in
git/ref/heads/main)
  if [[ ${TIP_ON_RECHECK+x} && "$(grep -Fc '/git/ref/heads/main ' calls)" -gt 1 ]]; then
    printf '%s\n' "$TIP_ON_RECHECK"
    [[ "${TIP_RECHECK_FAIL:-false}" == false ]]
  else
    echo "${TIP:-$GITHUB_SHA}"
  fi ;;
"compare/$GITHUB_SHA...${TIP:-${TIP_ON_RECHECK:-}}")
  jq -n --arg status "${RELATION:-diverged}" --arg sha "${BASE:-$GITHUB_SHA}" '{status:$status,merge_base_commit:{sha:$sha}}' ;;
"actions/runs?status=pending&per_page=100")
  if [[ "$(grep -Fc '/actions/runs?status=pending' calls)" -le "${UNCLEAR_READS:-0}" ]]; then
    echo "$UNCLEAR_LIST"
    exit 0
  fi
  printf '%s\n' "${PENDING_BODY:-{\"total_count\":0,\"workflow_runs\":[]\}}" ;;
"actions/workflows/ci.yaml/runs?branch=main&event=push&head_sha=$GITHUB_SHA&per_page=1")
  if [[ -n "${CI_DONE_AFTER:-}" && "$(grep -Fxc slept calls)" -lt "$CI_DONE_AFTER" ]]; then
    if [[ ${UNFINISHED_CI+x} ]]; then
      printf '%s\n' "$UNFINISHED_CI"
    else
      printf '{"workflow_runs":[{"id":46,"head_sha":"%s","head_branch":"main","event":"push",\n' "$GITHUB_SHA"
      printf '"path":".github/workflows/ci.yaml","status":"in_progress","conclusion":null}]}\n'
    fi
    exit 0
  fi
  if [[ ${CI_LIST_FILE+x} ]]; then
    cat "$CI_LIST_FILE"
  elif [[ ${CI_LIST_BODY+x} ]]; then
    printf '%s\n' "$CI_LIST_BODY"
  else
    jq -n --arg sha "$GITHUB_SHA" --arg status "${STATUS:-completed}" --arg result "${RESULT-success}" \
      --argjson id "${ID:-47}" '{workflow_runs:[{id:$id,head_sha:$sha,head_branch:"main",event:"push",
        path:".github/workflows/ci.yaml",status:$status,conclusion:($result | select(.!="") // null)}]}'
  fi
  [[ "${CI_LIST_REQUEST_FAIL:-false}" == false ]] || exit 22 ;;
"actions/runs/${ID:-47}")
  [[ "${CI_RUN_REQUEST_FAIL:-false}" == false ]] || exit 1
  if [[ ${CI_RUN_BODY+x} ]]; then
    printf '%s\n' "$CI_RUN_BODY"
  else
    jq -n --arg sha "$GITHUB_SHA" --arg status "${STATUS:-completed}" --arg result "${RESULT-success}" \
      --argjson id "${ID:-47}" --argjson attempt "${CURRENT:-2}" \
      '{id:$id,head_sha:$sha,head_branch:"main",event:"push",path:".github/workflows/ci.yaml",
        status:$status,conclusion:($result | select(.!="") // null),run_attempt:$attempt}'
  fi ;;
"commits/$GITHUB_SHA")
  [[ "${COMMIT_REQUEST_FAIL:-false}" == false ]] || exit 1
  if [[ ${COMMIT_BODY+x} ]]; then
    printf '%s\n' "$COMMIT_BODY"
  else
    jq -n --arg sha "$GITHUB_SHA" '{sha:$sha,commit:{verification:{verified:true}}}'
  fi ;;
*) exit 1 ;;
esac
API
cat >curl <<'PLATFORM'
#!/usr/bin/env bash
set -eu
headers="$*"
[[ $# -gt 0 && "${headers,,}" != *authorization:* ]]
base=https://api.github.com/repos/devantler-tech/platform
url="${!#}"
case "$url" in
"$base/issues/9008")
  echo reservation >>calls
  [[ "$RESERVATION_REQUEST_FAIL" == false ]] || exit 22
  printf '%s\n' "$RESERVATION_BODY" ;;
"$base/actions/workflows/"*"/runs?per_page=100"*)
  workflow="${url#"$base/actions/workflows/"}"
  workflow="${workflow%%/*}"
  case "$workflow ${url#*per_page=100}" in
  'ci.yaml &event=merge_group' | 'validate-main.yaml &event=push') ;;
  'cd.yaml ' | 'restore-stranded-prod.yaml ' | 'dr-rebuild.yaml ') ;;
  *) exit 1 ;;
  esac
  printf 'runs %s\n' "$workflow" >>calls
  [[ "${RUNS_REQUEST_FAIL:-}" != "$workflow" ]] || exit 22
  if [[ "${RUNS_WORKFLOW:-}" == "$workflow" && "$(grep -Fxc "runs $workflow" calls)" -le "${UNCLEAR_READS:-0}" ]]; then
    echo "$UNCLEAR_LIST"
    exit 0
  fi
  if [[ "${RUNS_WORKFLOW:-}" == "$workflow" ]]; then
    printf '%s\n' "$RUNS_BODY"
  else
    echo '{"total_count":0,"workflow_runs":[]}'
  fi ;;
*) exit 1 ;;
esac
PLATFORM
chmod +x gh date sleep curl
export PATH="$work:$PATH"

commit_change() {
  git commit --allow-empty -qm "$1"
  GITHUB_SHA="$(git rev-parse HEAD)"
}
expect() {
  : >output
  bash "$root/scripts/runtime-release-start.sh" "$1"
  local actual
  actual="$(cat output)"
  if [[ "$actual" != "$2" ]]; then
    printf '%s output: expected <%s>, got <%s>\n' "$1" "$2" "$actual" >&2
    return 1
  fi
}
reject() {
  : >output
  if bash "$root/scripts/runtime-release-start.sh" "${1:-confirm}" || [[ -s output ]]; then exit 1; fi
}
run_page() {
  jq -cn --arg status "$1" --arg workflow "$2" --arg event "$3" \
    '{total_count:1,workflow_runs:[{path:(".github/workflows/"+$workflow),event:$event,status:$status}]}'
}
lane_reads='^(reservation|merge queue|runs )'
clear_lane_reads="$(
  printf '%s\n' reservation 'merge queue'
  printf 'runs %s\n' "${production_workflows[@]}"
)"

mkdir -p .github
printf 'enabled\n' >.github/runtime-publication
git add .github/runtime-publication
commit_change 'feat: already released'
git tag v1.2.0
commit_change $'docs: explain the change\n\nfix: only in the body'
commit_change 'docs(privacy): review a notice'
: >calls
expect select ''
[[ "$(cat calls)" == "api repos/$GITHUB_REPOSITORY/git/ref/heads/main --jq .object.sha" ]]
commit_change 'fix(portal): allow a second try'
git tag v1.3.0-rc.1
git tag identity-9.0.0
commit_change 'docs: describe the fix'

# An eligible fix is waiting. Even the API stays untouched until opt-in.
automatic_start_is_opt_in() {
  : >calls
  (
    unset RUNTIME_AUTO_RELEASE_ENABLED
    expect select ''
    expect confirm ''
  )
  RUNTIME_AUTO_RELEASE_ENABLED='' expect select ''
  RUNTIME_AUTO_RELEASE_ENABLED=false expect select ''
  RUNTIME_PUBLICATION_ENABLED=false expect select ''
  RUNTIME_RELEASE_PAUSED=true expect select ''
  RUNTIME_RELEASE_PAUSED=true expect confirm ''
  [[ ! -s calls ]]
  expect select ci-run-id=47
}
automatic_start_is_opt_in

production_reservation_defers_automatic_releases() {
  local -x RUNTIME_RELEASE_WAIT_SIGNAL_ENABLED=true
  local open='{"number":9008,"state":"open"}'
  local select_ci="api repos/$GITHUB_REPOSITORY/actions/workflows/ci.yaml/runs?branch=main&event=push&head_sha=$GITHUB_SHA&per_page=1"
  local confirm_ci="api repos/$GITHUB_REPOSITORY/actions/runs/$ORIGINAL_CI_RUN_ID"
  local reads="$lane_reads|/actions/"

  : >calls
  RESERVATION_BODY="$open" expect select ''
  [[ "$(grep -E "$reads" calls)" == "$select_ci"$'\nreservation' ]]

  : >calls
  expect select ci-run-id=47
  RESERVATION_BODY="$open" expect confirm ''
  [[ "$(grep -E "$reads" calls)" == "$select_ci"$'\n'"$clear_lane_reads"$'\n'"$confirm_ci"$'\nreservation' ]]

  : >calls
  CURRENT=3 reject
  [[ "$(grep -E "$reads" calls)" == "$confirm_ci" ]]
}
production_reservation_defers_automatic_releases

unverified_reservation_defers_automatic_releases() {
  local -x RUNTIME_RELEASE_WAIT_SIGNAL_ENABLED=true
  local operation body
  for operation in select confirm; do
    RESERVATION_REQUEST_FAIL=true expect "$operation" ''
    for body in 'not JSON' '{"number":9008,"state":"pending"}' '{"number":9009,"state":"closed"}' \
      '{"number":9008,"state":"closed","pull_request":null}'; do
      RESERVATION_BODY="$body" expect "$operation" ''
    done
  done
}
unverified_reservation_defers_automatic_releases

queue_and_running_production_work_defer_automatic_releases() {
  local status workflow event body
  : >calls
  QUEUE_BODY="$occupied_queue" expect select ''
  [[ "$(grep -E "$lane_reads" calls)" == $'reservation\nmerge queue' ]]

  # Something entered the queue after selection.
  expect select ci-run-id=47
  QUEUE_BODY="$occupied_queue" expect confirm ''

  while read -r status workflow event; do
    body="$(run_page "$status" "$workflow" "$event")"
    RUNS_WORKFLOW="$workflow" RUNS_BODY="$body" expect select ''
    RUNTIME_RELEASE_WAIT_SIGNAL_ENABLED=true RUNS_WORKFLOW="$workflow" RUNS_BODY="$body" expect select waiting-on-platform=true
  done <<'RUNS'
queued cd.yaml workflow_dispatch
in_progress restore-stranded-prod.yaml workflow_dispatch
requested dr-rebuild.yaml workflow_dispatch
waiting validate-main.yaml push
pending ci.yaml merge_group
RUNS

  # A deploy or heal can take over after selection even with an empty queue.
  expect select ci-run-id=47
  RUNS_WORKFLOW=cd.yaml RUNS_BODY="$(run_page queued cd.yaml workflow_dispatch)" expect confirm ''
  expect select ci-run-id=47
  RUNS_WORKFLOW=ci.yaml RUNS_BODY="$(run_page in_progress ci.yaml merge_group)" expect confirm ''
  expect confirm confirmed-attempt=3
}
queue_and_running_production_work_defer_automatic_releases

only_a_scheduled_select_signals_platform_waits() {
  local -x RUNTIME_RELEASE_WAIT_SIGNAL_ENABLED=true
  local flag
  local ref="api repos/$GITHUB_REPOSITORY/git/ref/heads/main --jq .object.sha"
  local select_ci="api repos/$GITHUB_REPOSITORY/actions/workflows/ci.yaml/runs?branch=main&event=push&head_sha=$GITHUB_SHA&per_page=1"
  local run="api repos/$GITHUB_REPOSITORY/actions/runs/47"
  local commit="api repos/$GITHUB_REPOSITORY/commits/$GITHUB_SHA"

  : >calls
  QUEUE_BODY="$occupied_queue" expect select waiting-on-platform=true
  [[ "$(cat calls)" == "$(printf '%s\n' "$ref" "$select_ci" reservation 'merge queue' "$run" "$commit" "$ref")" ]]

  expect select ci-run-id=47
  QUEUE_BODY="$occupied_queue" expect confirm ''
  GITHUB_EVENT_NAME=workflow_dispatch QUEUE_BODY="$occupied_queue" RELEASE_MODE=release reject lane

  for flag in '' false True; do
    : >calls
    RUNTIME_RELEASE_WAIT_SIGNAL_ENABLED="$flag" QUEUE_BODY="$occupied_queue" expect select ''
    [[ "$(cat calls)" == "$(printf '%s\n' "$ref" "$select_ci" reservation 'merge queue')" ]]
  done
}
only_a_scheduled_select_signals_platform_waits

only_verified_ci_and_source_signal() {
  local -x RUNTIME_RELEASE_WAIT_SIGNAL_ENABLED=true QUEUE_BODY="$occupied_queue"
  local run commit edit previous_sha
  previous_sha="$(git rev-parse HEAD^)"
  run="$(jq -cn --arg sha "$GITHUB_SHA" \
    '{id:47,head_sha:$sha,head_branch:"main",event:"push",path:".github/workflows/ci.yaml",
      status:"completed",conclusion:"success",run_attempt:2}')"
  commit="$(jq -cn --arg sha "$GITHUB_SHA" '{sha:$sha,commit:{verification:{verified:true}}}')"

  CI_RUN_REQUEST_FAIL=true expect select ''
  CI_RUN_BODY='not JSON' expect select ''
  CI_RUN_BODY="$(jq -c --arg other "$previous_sha" '.head_sha=$other' <<<"$run")" expect select ''
  for edit in '.id=48' '.head_branch="other"' '.event="pull_request"' \
    '.path=".github/workflows/other.yaml"' '.status="in_progress"' '.conclusion="failure"' 'del(.path)'; do
    CI_RUN_BODY="$(jq -c "$edit" <<<"$run")" expect select ''
  done

  COMMIT_REQUEST_FAIL=true expect select ''
  COMMIT_BODY='not JSON' expect select ''
  COMMIT_BODY="$(jq -c --arg other "$previous_sha" '.sha=$other' <<<"$commit")" expect select ''
  for edit in '.commit.verification.verified=false' \
    '.commit.verification.verified="true"' 'del(.commit.verification)'; do
    COMMIT_BODY="$(jq -c "$edit" <<<"$commit")" expect select ''
  done

  : >calls
  TIP="$previous_sha" expect select ''
  : >calls
  TIP_ON_RECHECK="$previous_sha" expect select ''
  : >calls
  TIP_ON_RECHECK="$GITHUB_SHA" TIP_RECHECK_FAIL=true expect select ''
}
only_verified_ci_and_source_signal

only_enabled_source_policy_signals() {
  local -x RUNTIME_RELEASE_WAIT_SIGNAL_ENABLED=true QUEUE_BODY="$occupied_queue"
  local original="$GITHUB_SHA" contents
  for contents in $'disabled\n' 'enabled' $'enabled\n\n'; do
    printf '%s' "$contents" >.github/runtime-publication
    git add .github/runtime-publication
    commit_change 'fix: test another source policy'
    : >calls
    expect select ''
    if grep -Eq '/(actions/runs|commits)/' calls; then exit 1; fi
  done
  git checkout -q --detach "$original"
  GITHUB_SHA="$original"
}
only_enabled_source_policy_signals

unverified_queue_or_workflow_runs_defer_automatic_releases() {
  local -x RUNTIME_RELEASE_WAIT_SIGNAL_ENABLED=true
  local operation body
  for operation in select confirm; do
    QUEUE_REQUEST_FAIL=true expect "$operation" ''
    for body in 'not JSON' '{"data":{"repository":{"mergeQueue":null}}}' \
      '{"data":{"repository":{"mergeQueue":{"entries":{"totalCount":"0"}}}}}' \
      '{"data":{"repository":{"mergeQueue":{"entries":{"totalCount":1}}}},"errors":[{"message":"partial result"}]}'; do
      QUEUE_BODY="$body" expect "$operation" ''
    done
    RUNS_REQUEST_FAIL=cd.yaml expect "$operation" ''
    for body in 'not JSON' '{"total_count":101,"workflow_runs":[]}' \
      '{"total_count":2,"workflow_runs":[{"path":".github/workflows/cd.yaml","event":"workflow_dispatch","status":"completed"}]}' \
      '{"total_count":"0","workflow_runs":[]}' \
      '{"total_count":1,"workflow_runs":[{"event":"push","status":"completed"}]}' \
      '{"total_count":1,"workflow_runs":[{"path":".github/workflows/cd.yaml","event":"push"}]}' \
      '{"total_count":1,"workflow_runs":[{"path":".github/workflows/ci.yaml","event":"push","status":"completed"}]}'; do
      RUNS_WORKFLOW=cd.yaml RUNS_BODY="$body" expect "$operation" ''
    done
    # GitHub did not apply the event, so a pull request could hide the deployments.
    RUNS_WORKFLOW=ci.yaml RUNS_BODY="$(run_page completed ci.yaml pull_request)" expect "$operation" ''
  done
}
unverified_queue_or_workflow_runs_defer_automatic_releases

# GitHub counts a run a moment before it lists it.
an_unclear_run_list_is_read_again() {
  local -x UNCLEAR_LIST='{"total_count":1,"workflow_runs":[]}'
  local -x RUNS_WORKFLOW=ci.yaml RUNS_BODY='{"total_count":0,"workflow_runs":[]}'

  : >calls
  UNCLEAR_READS=1 expect select ci-run-id=47
  [[ "$(grep -Fxc 'runs ci.yaml' calls)" == 2 && "$(grep -Fxc reread calls)" == 1 ]]
  : >calls
  UNCLEAR_READS=2 expect confirm confirmed-attempt=3
  [[ "$(grep -Fxc 'runs ci.yaml' calls)" == 3 ]]

  # It stays unclear, so nothing starts.
  : >calls
  UNCLEAR_READS=3 expect select ''
  [[ "$(grep -Fxc 'runs ci.yaml' calls)" == 3 ]]

  # A clear answer is never questioned.
  : >calls
  RUNS_BODY="$(run_page in_progress ci.yaml merge_group)" expect select ''
  [[ "$(grep -Fxc 'runs ci.yaml' calls)" == 1 ]]
  if grep -Fxq reread calls; then exit 1; fi
  : >calls
  UNCLEAR_READS=1 RUNS_BODY="$(run_page in_progress ci.yaml merge_group)" expect select ''
  [[ "$(grep -Fxc 'runs ci.yaml' calls)" == 2 ]]
}
an_unclear_run_list_is_read_again

finished_platform_work_does_not_defer_releases() {
  local -x RUNTIME_RELEASE_WAIT_SIGNAL_ENABLED=true
  local body
  # A full page of a longer history is complete for this question.
  body="$(jq -cn '{total_count:2500,workflow_runs:[range(100) |
    {path:".github/workflows/ci.yaml",event:"merge_group",status:"completed"}]}')"
  RUNS_WORKFLOW=ci.yaml RUNS_BODY="$body" expect select ci-run-id=47
  RUNS_WORKFLOW=ci.yaml RUNS_BODY="$body" expect confirm confirmed-attempt=3
  body="$(jq -c '.workflow_runs[19].status="in_progress"' <<<"$body")"
  RUNS_WORKFLOW=ci.yaml RUNS_BODY="$body" expect select waiting-on-platform=true
}
finished_platform_work_does_not_defer_releases

expect_ci_summary() {
  local status="$1" run="$2" waits="$3" exit_status="${4:-0}" expected actual=0
  local ci_query="api repos/$GITHUB_REPOSITORY/actions/workflows/ci.yaml/runs?branch=main&event=push&head_sha=$GITHUB_SHA&per_page=1"
  printf '%s\n\n' "$CI_INITIAL_SUMMARY" >summary
  : >calls
  : >output
  bash "$root/scripts/runtime-release-start.sh" select || actual=$?
  if [[ "$exit_status" == failure ]]; then
    [[ "$actual" != 0 ]]
  else
    [[ "$actual" == "$exit_status" ]]
  fi
  [[ ! -s output ]]
  expected="$(
    printf '%s\n\n## Release deferred on main CI\n\n' "$CI_INITIAL_SUMMARY"
    printf -- '- Source commit %s\n- Main CI status **%s**\n' "$GITHUB_SHA" "$status"
    if [[ -n "$run" ]]; then
      printf -- '- [View CI run %s](https://github.com/devantler-tech/business-site/actions/runs/%s)\n' "$run" "$run"
    fi
  )"
  if [[ "$(cat summary)" != "$expected" ]]; then
    printf 'Expected summary:\n%s\nActual summary:\n' "$expected" >&2
    cat summary >&2
    return 1
  fi
  [[ "$(grep -Fxc slept calls || :)" == "$waits" ]]
  [[ "$(grep -Fxc "$ci_query" calls || :)" == "$((waits + 1))" ]]
  [[ "$(grep -Fc '/actions/runs?status=pending' calls || :)" == "$waits" ]]
  if grep -Eq "$lane_reads" calls; then return 1; fi
}

# Check both the initial poll and a changed result at the last read.
only_successful_ci_releases() {
  local clear_queue="$QUEUE_BODY"
  local -x RUNTIME_RELEASE_WAIT_SIGNAL_ENABLED=true QUEUE_BODY="$occupied_queue"
  local -x GITHUB_STEP_SUMMARY="$work/summary" CI_INITIAL_SUMMARY='Existing summary' CI_MAY_WAIT=true
  local success=success runs
  : >calls
  RESULT=failure reject
  RESULT=cancelled reject
  STATUS=in_progress RESULT='' reject
  STATUS=in_progress reject
  CURRENT=3 reject
  if grep -Eq "$lane_reads" calls; then exit 1; fi
  QUEUE_BODY="$clear_queue" expect confirm confirmed-attempt=3

  # A stale success cannot make a running attempt eligible either.
  CI_DONE_AFTER=30 STATUS=in_progress expect_ci_summary Running 47 30
  CI_DONE_AFTER=30 STATUS=queued RESULT='' expect_ci_summary Pending 47 30
  CI_LIST_BODY='{"workflow_runs":[]}' expect_ci_summary Missing '' 30
  CI_DONE_AFTER=2 RESULT=cancelled expect_ci_summary Cancelled 47 2
  CI_LIST_REQUEST_FAIL=true expect_ci_summary Unreadable '' 0 22
  CI_DONE_AFTER=2 CI_LIST_BODY='not JSON' expect_ci_summary Unreadable '' 2 failure
  printf '{"workflow_runs":[{"status":"completed","conclusion":"%s\000%s","id":47}]}\n' \
    "${success:0:4}" "${success:4}" >ci-with-nul
  CI_LIST_FILE=ci-with-nul expect_ci_summary Unreadable '' 0 failure
  CI_LIST_BODY='{"workflow_runs":[{"status":"completed","conclusion":"success","id":0}]}' \
    expect_ci_summary Unreadable '' 0 1

  # Earlier successes, with either SHA, cannot replace the latest exact-source result.
  runs="$(jq -cn --arg sha "$GITHUB_SHA" --arg older "$(git rev-parse HEAD^)" '
    {id:49,head_sha:$sha,head_branch:"main",event:"push",path:".github/workflows/ci.yaml",
      status:"completed",conclusion:"failure",html_url:"https://example.invalid"} as $latest
    | {workflow_runs:[$latest,($latest|.id=48|.conclusion="success"),
        ($latest|.id=47|.head_sha=$older|.conclusion="success")]}')"
  CI_LIST_BODY="$runs" expect_ci_summary Failed 49 0
  CI_LIST_BODY="$(jq -c '.workflow_runs=[.workflow_runs[2]|.conclusion="failure"]' <<<"$runs")" \
    expect_ci_summary Unreadable '' 0
  CI_LIST_BODY="$(jq -c '.workflow_runs[0].id="49](https://example.invalid)"' <<<"$runs")" \
    expect_ci_summary Failed '' 0
}
only_successful_ci_releases

# A merge during the wait must not start it over, and the wait must not hold up
# the publisher or a person in the same queue.
waits_for_its_own_ci() {
  local -x CI_MAY_WAIT=true CI_DONE_AFTER=2
  local -x GITHUB_STEP_SUMMARY="$work/summary" CI_INITIAL_SUMMARY=''
  local next=3434343434343434343434343434343434343434 workflow
  : >summary
  : >calls
  expect select ci-run-id=47
  [[ "$(grep -Fxc slept calls)" == 2 && "$(grep -Fc '/actions/runs?status=pending' calls)" == 2 ]]
  : >calls
  UNFINISHED_CI='{"workflow_runs":[]}' expect select ci-run-id=47
  : >calls
  CI_LIST_BODY='{"workflow_runs":[{"status":"completed","conclusion":"success","id":47}]}' \
    expect select ci-run-id=47

  # The next commit landed during the wait.
  : >calls
  TIP_ON_RECHECK="$next" RELATION=ahead expect select ci-run-id=47
  : >calls
  TIP_ON_RECHECK="$next" expect select ''
  : >calls
  TIP_ON_RECHECK="$next" RELATION=ahead BASE="$next" expect select ''

  # This run was already out of date when it started, so it never waits.
  : >calls
  TIP="$next" RELATION=ahead expect select ''
  if grep -Fxq slept calls; then exit 1; fi

  for workflow in publish-runtime release-runtime; do
    : >calls
    PENDING_BODY="$(run_page pending "$workflow.yaml" release)" expect select ''
    if grep -Fxq slept calls; then exit 1; fi
  done
  # Another release step is listed a moment after it is counted.
  local -x UNCLEAR_LIST='{"total_count":1,"workflow_runs":[]}'
  : >calls
  UNCLEAR_READS=2 expect select ci-run-id=47
  [[ "$(grep -Fc '/actions/runs?status=pending' calls)" == 4 && "$(grep -Fxc slept calls)" == 2 ]]
  : >calls
  UNCLEAR_READS=3 expect select ''
  [[ "$(grep -Fc '/actions/runs?status=pending' calls)" == 3 ]]
  : >calls
  UNCLEAR_READS=1 PENDING_BODY="$(run_page pending publish-runtime.yaml release)" expect select ''
  [[ "$(grep -Fc '/actions/runs?status=pending' calls)" == 2 ]]
  : >calls
  PENDING_BODY='{"total_count":101,"workflow_runs":[]}' expect select ''
  PENDING_BODY='not JSON' expect select ''
  : >calls
  PENDING_BODY="$(run_page pending auto-release-runtime.yaml schedule)" expect select ci-run-id=47
  [[ ! -s summary ]]
}
waits_for_its_own_ci

# One poll saw the old head. The next one sees the whole batch, even if a
# green release run made no tag, and stops once a stable tag exists.
older="$GITHUB_SHA"
commit_change 'feat!: change the order'
newer="$GITHUB_SHA"
git checkout -q --detach "$older"
GITHUB_SHA="$older" TIP="$newer" expect confirm ''
GITHUB_SHA="$older" TIP="$newer" RELATION=ahead BASE="$newer" expect confirm ''
GITHUB_SHA="$older" TIP="$newer" RELATION=ahead expect confirm confirmed-attempt=3
GITHUB_SHA="$older" TIP="$newer" RELATION=ahead CURRENT=3 reject
git checkout -q --detach "$newer"
ID=48 expect select ci-run-id=48
expect select ci-run-id=47
git tag v1.3.0
expect select ''
commit_change 'fix: next release'

# Model a release that passed its final check before three squash merges.
merges_during_release() {
  local releasing first second newest stale
  expect select ci-run-id=47
  expect confirm confirmed-attempt=3
  releasing="$GITHUB_SHA"
  commit_change 'feat: add the order form'
  first="$GITHUB_SHA"
  commit_change 'fix: keep the delivery address'
  second="$GITHUB_SHA"
  commit_change 'docs: explain how to order'
  newest="$GITHUB_SHA"
  git tag v1.3.1 "$releasing"

  # Queued polls for earlier heads cannot release intermediate versions.
  : >calls
  for stale in "$first" "$second"; do
    git checkout -q --detach "$stale"
    GITHUB_SHA="$stale" TIP="$newest" expect select ''
  done
  git checkout -q --detach "$newest"
  ID=50 expect select ci-run-id=50
  ID=50 ORIGINAL_CI_RUN_ID=50 expect confirm confirmed-attempt=3
  git tag v1.4.0
  expect select ''
  expect select ''
  [[ "$(git rev-list --count v1.3.1..v1.4.0)" == 3 ]]
  [[ "$(grep -c 'ci.yaml/runs?' calls)" == 1 && "$(grep -c '/actions/runs/50$' calls)" == 1 ]]
}
merges_during_release
commit_change 'fix: change the invoice date'

# Run the configured prepare hook in a fresh process, like the queued release
# job. Its first write would be a tag. Keep that write in the fixture repository.
try_tag() {
  node --input-type=module - "$root" "$1" "$2" <<'NODE'
import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';

const [root, instant, tag] = process.argv.slice(2);
const config = JSON.parse(readFileSync(root + '/.releaserc', 'utf8'));
const nextRelease = { gitHead: process.env.GITHUB_SHA };
Date.now = () => Date.parse(instant);
if (config.prepare) {
  const { prepare } = await import(root + '/' + config.prepare);
  await prepare({}, { env: process.env, nextRelease, logger: console });
}
execFileSync('git', ['tag', tag, nextRelease.gitHead]);
NODE
}

released_during_backup() {
  expect select ci-run-id=47
  expect confirm confirmed-attempt=3
  try_tag '2026-07-14T01:30Z' v1.4.1
  [[ "$(git rev-parse refs/tags/v1.4.1)" == "$GITHUB_SHA" ]]
  expect select ''
}
released_during_backup
commit_change 'fix: keep the next delivery date'

GITHUB_EVENT_NAME=workflow_dispatch
# Manual release checks both boundaries even with automatic releases paused.
mkdir -p deploy scripts .runtime-publisher/.github/scripts
cp "$root/scripts/runtime-release-start.sh" scripts/
cat >.runtime-publisher/.github/scripts/prepare-prebuilt-webapp.sh <<'VERIFY'
echo verifier >>"$RUNNER_TEMP/calls"
VERIFY
export RUNNER_TEMP="$work" PREBUILT_CI_READ_TOKEN=fixture IMAGE_DIGEST=image PUBLIC_DIGEST=public
export RUNTIME_AUTO_RELEASE_ENABLED=false RUNTIME_RELEASE_PAUSED=true

: >calls
ORIGINAL_CI_RUN_ID='' ORIGINAL_CI_RUN_ATTEMPT='' RELEASE_MODE=release expect lane ''
[[ "$(grep -E "$lane_reads|/actions/runs/" calls)" == "$clear_lane_reads" ]]
QUEUE_BODY="$occupied_queue" RELEASE_MODE=release reject lane
RUNS_REQUEST_FAIL=cd.yaml RELEASE_MODE=release reject lane
TIP="$older" RELEASE_MODE=release reject

verify_origin() {
  : >calls
  : >output
  bash "$root/scripts/verify-runtime-origin.sh" >message 2>&1
}
refuse_origin() {
  if verify_origin || [[ -s output ]]; then exit 1; fi
}

confirm_ci="api repos/$GITHUB_REPOSITORY/actions/runs/$ORIGINAL_CI_RUN_ID"
confirmation_reads="$lane_reads|^verifier$|/actions/runs/"

# The lane was clear before verification but a recovery can start in between.
RUNS_WORKFLOW=dr-rebuild.yaml RUNS_BODY="$(run_page waiting dr-rebuild.yaml workflow_dispatch)" RELEASE_MODE=release refuse_origin
[[ "$(grep -E "$confirmation_reads" calls)" == $'verifier\n'"$confirm_ci"$'\n'"$clear_lane_reads" ]]
RELEASE_MODE=release verify_origin
[[ "$(cat output)" == confirmed-attempt=3 ]]
[[ "$(grep -E "$confirmation_reads" calls)" == $'verifier\n'"$confirm_ci"$'\n'"$clear_lane_reads" ]]

# Dry runs still require the admitted source-CI attempt but only report waits.
QUEUE_BODY="$occupied_queue" RELEASE_MODE=dry-run verify_origin
grep -Eq '^Release would wait: .+' message
[[ ! -s output && "$(grep -E "$confirmation_reads" calls)" == $'verifier\n'"$confirm_ci"$'\nreservation\nmerge queue' ]]
RUNS_REQUEST_FAIL=cd.yaml RELEASE_MODE=dry-run verify_origin
grep -Eq '^Release would wait: .+' message
[[ ! -s output ]]
RELEASE_MODE=dry-run verify_origin
[[ ! -s output && "$(grep -E "$confirmation_reads" calls)" == $'verifier\n'"$confirm_ci"$'\n'"$clear_lane_reads" ]]
CURRENT=3 RELEASE_MODE=dry-run refuse_origin
[[ "$(grep -E "$confirmation_reads" calls)" == $'verifier\n'"$confirm_ci" ]]

# Already published tags keep the original verifier and do not enter the lane.
QUEUE_BODY="$occupied_queue" GITHUB_EVENT_NAME=release GITHUB_REF=refs/tags/v1.4.1 RELEASE_MODE=release verify_origin
[[ ! -s output && "$(cat calls)" == verifier ]]
echo 'Automatic release selection and manual start passed.'

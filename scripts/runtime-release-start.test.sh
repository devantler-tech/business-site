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
  (.on|keys)==["schedule"] and .permissions=={} and
  .concurrency==$hand.concurrency and .concurrency==$publish[0].concurrency and
  .concurrency.queue=="max" and .concurrency["cancel-in-progress"]==false and
  .jobs.select.permissions=={"contents":"read","actions":"read"} and
  (.jobs.select.if | contains("vars.RUNTIME_AUTO_RELEASE_ENABLED == \u0027true\u0027") and
    contains("vars.RUNTIME_RELEASE_PAUSED")) and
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
  .jobs.admit.outputs["image-digest"]=="${{ steps.admit.outputs.image-digest }}" and
  .jobs.release.needs==["admit","checkout-candidate"] and
  (.jobs.release.if | split(" ") | map(select(length>0)) | join(" ")) ==
    "needs.admit.outputs.confirmed-attempt == github.run_attempt && needs.checkout-candidate.result == \u0027success\u0027 && vars.RUNTIME_AUTO_RELEASE_ENABLED == \u0027true\u0027 && vars.RUNTIME_PUBLICATION_ENABLED == \u0027true\u0027 && (vars.RUNTIME_RELEASE_PAUSED == \u0027\u0027 || vars.RUNTIME_RELEASE_PAUSED == \u0027false\u0027)" and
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
export ORIGINAL_CI_RUN_ID=47 ORIGINAL_CI_RUN_ATTEMPT=2
export RESERVATION_BODY='{"number":9008,"state":"closed"}' RESERVATION_REQUEST_FAIL=false
export QUEUE_BODY='{"data":{"repository":{"mergeQueue":{"entries":{"totalCount":0}}}}}'
occupied_queue='{"data":{"repository":{"mergeQueue":{"entries":{"totalCount":1}}}}}'
active_statuses=(queued in_progress requested waiting pending)

# It is 03:30 in Copenhagen, in the middle of the nightly backup. No release waits for it.
cat >./date <<'CLOCK'
#!/usr/bin/env bash
echo 0330
CLOCK
cat >./sleep <<'WAIT'
#!/usr/bin/env bash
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
  echo "${TIP:-$GITHUB_SHA}" ;;
"compare/$GITHUB_SHA...${TIP:-}")
  jq -n --arg status "${RELATION:-diverged}" --arg sha "${BASE:-$GITHUB_SHA}" '{status:$status,merge_base_commit:{sha:$sha}}' ;;
"actions/workflows/ci.yaml/runs?branch=main&event=push&head_sha=$GITHUB_SHA&per_page=1")
  jq -n --arg status "${STATUS:-completed}" --arg result "${RESULT-success}" --argjson id "${ID:-47}" \
    '{workflow_runs:[{id:$id,status:$status,conclusion:($result | select(.!="") // null)}]}' ;;
"actions/runs/${ID:-47}")
  jq -n --arg sha "$GITHUB_SHA" --arg status "${STATUS:-completed}" --arg result "${RESULT-success}" \
    --argjson id "${ID:-47}" --argjson attempt "${CURRENT:-2}" \
    '{id:$id,head_sha:$sha,status:$status,conclusion:($result | select(.!="") // null),run_attempt:$attempt}' ;;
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
"$base/actions/runs?status="*"&per_page=100")
  status="${url#*status=}"
  status="${status%&per_page=100}"
  case "$status" in queued|in_progress|requested|waiting|pending) ;; *) exit 1 ;; esac
  printf 'runs %s\n' "$status" >>calls
  [[ "${RUNS_REQUEST_FAIL:-}" != "$status" ]] || exit 22
  if [[ "${RUNS_STATUS:-}" == "$status" ]]; then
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
  [[ "$(cat output)" == "$2" ]]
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
  printf 'runs %s\n' "${active_statuses[@]}"
)"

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
  local status workflow event
  : >calls
  QUEUE_BODY="$occupied_queue" expect select ''
  [[ "$(grep -E "$lane_reads" calls)" == $'reservation\nmerge queue' ]]

  # Something entered the queue after selection.
  expect select ci-run-id=47
  QUEUE_BODY="$occupied_queue" expect confirm ''

  while read -r status workflow event; do
    RUNS_STATUS="$status" RUNS_BODY="$(run_page "$status" "$workflow" "$event")" expect select ''
  done <<'RUNS'
queued cd.yaml workflow_dispatch
in_progress restore-stranded-prod.yaml workflow_dispatch
requested dr-rebuild.yaml workflow_dispatch
waiting validate-main.yaml push
pending ci.yaml merge_group
RUNS

  # A deploy or heal can take over after selection even with an empty queue.
  expect select ci-run-id=47
  RUNS_STATUS=queued RUNS_BODY="$(run_page queued cd.yaml workflow_dispatch)" expect confirm ''
  expect select ci-run-id=47
  RUNS_STATUS=in_progress RUNS_BODY="$(run_page in_progress ci.yaml merge_group)" expect confirm ''
  expect confirm confirmed-attempt=3
}
queue_and_running_production_work_defer_automatic_releases

unverified_queue_or_workflow_runs_defer_automatic_releases() {
  local operation body
  for operation in select confirm; do
    QUEUE_REQUEST_FAIL=true expect "$operation" ''
    for body in 'not JSON' '{"data":{"repository":{"mergeQueue":null}}}' \
      '{"data":{"repository":{"mergeQueue":{"entries":{"totalCount":"0"}}}}}' \
      '{"data":{"repository":{"mergeQueue":{"entries":{"totalCount":0}}}},"errors":[{"message":"partial result"}]}'; do
      QUEUE_BODY="$body" expect "$operation" ''
    done
    RUNS_REQUEST_FAIL=waiting expect "$operation" ''
    for body in 'not JSON' '{"total_count":101,"workflow_runs":[]}' \
      '{"total_count":1,"workflow_runs":[{"event":"push","status":"waiting"}]}' \
      '{"total_count":1,"workflow_runs":[{"path":".github/workflows/ci.yaml","event":"push","status":"completed"}]}'; do
      RUNS_STATUS=waiting RUNS_BODY="$body" expect "$operation" ''
    done
  done
}
unverified_queue_or_workflow_runs_defer_automatic_releases

unrelated_platform_work_does_not_defer_releases() {
  local body
  body="$(jq -cn '{total_count:3,workflow_runs:[
    {path:".github/workflows/ci.yaml",event:"push",status:"in_progress"},
    {path:".github/workflows/ci.yaml",event:"pull_request",status:"in_progress"},
    {path:".github/workflows/example.yaml",event:"merge_group",status:"in_progress"}]}')"
  RUNS_STATUS=in_progress RUNS_BODY="$body" expect select ci-run-id=47
  RUNS_STATUS=in_progress RUNS_BODY="$body" expect confirm confirmed-attempt=3
}
unrelated_platform_work_does_not_defer_releases

# Check both the initial poll and a changed result at the last read.
only_successful_ci_releases() {
  local result
  : >calls
  for result in failure cancelled; do
    RESULT="$result" expect select ''
    RESULT="$result" reject
  done
  STATUS=in_progress RESULT='' expect select ''
  STATUS=in_progress RESULT='' reject
  # A stale success cannot make a running attempt eligible either.
  STATUS=in_progress expect select ''
  STATUS=in_progress reject
  CURRENT=3 reject
  if grep -Eq "$lane_reads" calls; then exit 1; fi
  expect confirm confirmed-attempt=3
}
only_successful_ci_releases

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
RUNS_REQUEST_FAIL=waiting RELEASE_MODE=release reject lane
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
RUNS_STATUS=waiting RUNS_BODY="$(run_page waiting dr-rebuild.yaml workflow_dispatch)" RELEASE_MODE=release refuse_origin
[[ "$(grep -E "$confirmation_reads" calls)" == $'verifier\n'"$confirm_ci"$'\nreservation\nmerge queue\nruns queued\nruns in_progress\nruns requested\nruns waiting' ]]
RELEASE_MODE=release verify_origin
[[ "$(cat output)" == confirmed-attempt=3 ]]
[[ "$(grep -E "$confirmation_reads" calls)" == $'verifier\n'"$confirm_ci"$'\n'"$clear_lane_reads" ]]

# Dry runs still require the admitted source-CI attempt but only report waits.
QUEUE_BODY="$occupied_queue" RELEASE_MODE=dry-run verify_origin
grep -Eq '^Release would wait: .+' message
[[ ! -s output && "$(grep -E "$confirmation_reads" calls)" == $'verifier\n'"$confirm_ci"$'\nreservation\nmerge queue' ]]
RUNS_REQUEST_FAIL=waiting RELEASE_MODE=dry-run verify_origin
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

#!/usr/bin/env bash
# Run the real selector against Git history, UTC instants and local API responses.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# The automatic caller must take the same read-only steps and use the same
# pinned release tool as the manual one. Only the admission inputs differ.
cd "$root/.github/workflows"
yq -o=json '.' release-runtime.yaml >"$work/manual"
yq -o=json '.' publish-runtime.yaml >"$work/publish"
yq -o=json '.' auto-release-runtime.yaml | jq -e --slurpfile manual "$work/manual" --slurpfile publish "$work/publish" '
  $manual[0] as $hand | .jobs.admit.steps as $s |
  (.on|keys)==["schedule"] and .permissions=={} and
  .concurrency==$hand.concurrency and .concurrency==$publish[0].concurrency and
  .concurrency.queue=="max" and .concurrency["cancel-in-progress"]==false and
  .jobs.select.permissions=={"contents":"read","actions":"read"} and
  (.jobs.select.if | contains("vars.RUNTIME_AUTO_RELEASE_ENABLED == \u0027true\u0027") and
    contains("vars.RUNTIME_RELEASE_PAUSED")) and
  .jobs.admit.needs=="select" and .jobs.admit.permissions==$hand.jobs.admit.permissions and
  $hand.jobs.admit.steps[-1].env.RELEASE_MODE=="${{ inputs.mode }}" and
  ($s[:-1] | map(del(.env.RELEASE_MODE,.env.EXPECTED_CI_RUN_ID))) ==
    ($hand.jobs.admit.steps | map(del(.env.RELEASE_MODE,.env.RUNTIME_PUBLICATION_ENABLED))) and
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
export ORIGINAL_CI_RUN_ID=47 ORIGINAL_CI_RUN_ATTEMPT=2 UTC_TIME='2026-07-14 08:00Z'
export RESERVATION_BODY='{"number":9008,"state":"closed"}' RESERVATION_REQUEST_FAIL=false
system_date="$(command -v date)"
export system_date

cat >./date <<'CLOCK'
#!/usr/bin/env bash
[[ "$TZ" == Europe/Copenhagen ]] || exit 1
if [[ -e cross && -s calls ]]; then UTC_TIME='2026-07-14 01:00Z'; fi
if [[ -f waited ]]; then UTC_TIME='2026-07-14 03:30Z'; fi
exec "$system_date" --date "$UTC_TIME" "$@"
CLOCK
cat >./sleep <<'WAIT'
#!/usr/bin/env bash
[[ ! -e waited ]] || exit 1
touch waited
WAIT
cat >gh <<'API'
#!/usr/bin/env bash
set -eu
echo "$*" >>calls
[[ "$1" == api && "$2" == "repos/$GITHUB_REPOSITORY/"* ]]
case "${2#repos/"$GITHUB_REPOSITORY"/}" in
git/ref/heads/main)
  if [[ -e cross && -e waited ]]; then echo moved; else echo "${TIP:-$GITHUB_SHA}"; fi ;;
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
cat >curl <<'RESERVATION'
#!/usr/bin/env bash
set -eu
echo curl >>calls
[[ $# -gt 0 && "${!#}" == https://api.github.com/repos/devantler-tech/platform/issues/9008 ]]
[[ "$RESERVATION_REQUEST_FAIL" == false ]] || exit 22
printf '%s\n' "$RESERVATION_BODY"
RESERVATION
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
  if bash "$root/scripts/runtime-release-start.sh" confirm || [[ -s output ]]; then exit 1; fi
}

commit_change 'feat: already released'
git tag v1.2.0
commit_change $'docs: explain the change\n\nfix: only in the body'
commit_change 'docs(privacy): review a notice'
expect select ''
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
  local reads='^curl$|/actions/'

  : >calls
  RESERVATION_BODY="$open" expect select ''
  [[ "$(grep -E "$reads" calls)" == curl ]]

  : >calls
  expect select ci-run-id=47
  RESERVATION_BODY="$open" expect confirm ''
  [[ "$(grep -E "$reads" calls)" == $'curl\n'"$select_ci"$'\n'"$confirm_ci"$'\ncurl' ]]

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

# Check both the initial poll and a changed result at the last read.
only_successful_ci_releases() {
  local result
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

queued_during_backup() {
  UTC_TIME='2026-07-14 00:59Z' expect confirm confirmed-attempt=3
  # 02:59 in Copenhagen at handoff, 03:01 when the release job gets a runner.
  try_tag '2026-07-14T01:01Z' v1.4.1
  if git rev-parse --verify --quiet refs/tags/v1.4.1; then
    echo 'Queued automatic release created a tag at 03:01 in Copenhagen' >&2
    exit 1
  fi
  try_tag '2026-01-14T02:00Z' v1.4.1
  try_tag '2026-01-14T04:29Z' v1.4.1
  [[ -z "$(git tag --list v1.4.1)" ]]
  GITHUB_EVENT_NAME=workflow_dispatch try_tag '2026-07-14T01:01Z' manual
  [[ "$(git rev-parse refs/tags/manual)" == "$GITHUB_SHA" ]]
  UTC_TIME='2026-07-14 03:30Z' expect select ci-run-id=47
  try_tag '2026-07-14T03:30Z' v1.4.1
  [[ "$(git rev-parse refs/tags/v1.4.1)" == "$GITHUB_SHA" ]]
  expect select ''
}
queued_during_backup
commit_change 'fix: keep the next delivery date'

# Same local boundaries in winter and summer, including both clock changes.
for instant in '01-14 02:00' '01-14 04:29' '07-14 01:00' '07-14 03:29' '03-29 01:00' '10-25 02:00'; do
  UTC_TIME="2026-${instant}Z" expect select ''
  UTC_TIME="2026-${instant}Z" expect confirm ''
done
for instant in '01-14 01:59' '01-14 04:30' '07-14 00:59' '07-14 03:30'; do
  UTC_TIME="2026-${instant}Z" expect confirm confirmed-attempt=3
done
[[ ! -e waited ]]
GITHUB_EVENT_NAME=workflow_dispatch
# The manual caller still reaches the final guard with automation disabled.
mkdir -p deploy scripts .runtime-publisher/.github/scripts
cp "$root/scripts/runtime-release-start.sh" scripts/
echo 'exit 0' >.runtime-publisher/.github/scripts/prepare-prebuilt-webapp.sh
export RUNNER_TEMP="$work" PREBUILT_CI_READ_TOKEN=fixture IMAGE_DIGEST=image PUBLIC_DIGEST=public
export RUNTIME_AUTO_RELEASE_ENABLED=false RUNTIME_RELEASE_PAUSED=true
RESERVATION_BODY='{"number":9008,"state":"open"}'
: >calls
: >output
UTC_TIME='2026-07-14 01:30Z' RELEASE_MODE=dry-run bash "$root/scripts/verify-runtime-origin.sh"
[[ ! -e waited && ! -s output ]]
UTC_TIME='2026-07-14 01:30Z' RELEASE_MODE=release bash "$root/scripts/verify-runtime-origin.sh"
[[ -f waited && "$(cat output)" == confirmed-attempt=3 ]]
TIP="$older" reject
[[ "$(grep -c '^curl$' calls)" == 0 ]]
# Backup begins during an API call. Main changes while the manual caller waits.
mv waited earlier
: >calls
touch cross
UTC_TIME='2026-07-14 00:59Z' reject
[[ -e waited && "$(grep -c git/ref/heads/main calls)" == 2 ]]
[[ "$(grep -c '^curl$' calls)" == 0 ]]
echo 'Automatic release selection, backup and manual start passed.'

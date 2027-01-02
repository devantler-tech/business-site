#!/usr/bin/env bash
# A successful call to the release tool is not proof of a release.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
dir="$(mktemp -d)"
trap 'rm -rf "$dir"' EXIT
cd "$dir"
call="$root/.github/workflows/auto-release-runtime.yaml"
yq -o=json . "$call" | jq -e '.jobs.result.needs == ["admit","release"] and
  .jobs.result.permissions == {"contents":"read"} and
  (.jobs.result.if | contains("always()") and contains("needs.admit.outputs.confirmed-attempt")) and
  .jobs.result.steps[-1].run == "bash scripts/runtime-release-result.sh" and
  .jobs.result.steps[-1]."continue-on-error" == null and
  .on.schedule[0].cron == "3,13,23,33,43,53 * * * *"' >/dev/null || {
  echo 'A green no-op would go unreported or have no scheduled retry.' >&2
  exit 1
}
git init -q
git config user.name Fixture
git config user.email check@example.invalid
git -c commit.gpgsign=false commit --allow-empty -qm 'feat: show release dates'
export GITHUB_SHA GITHUB_REPOSITORY=devantler-tech/business-site GITHUB_REF=refs/heads/main
GITHUB_SHA="$(git rev-parse HEAD)"
export GITHUB_EVENT_NAME=schedule GITHUB_OUTPUT="$dir/output" GITHUB_STEP_SUMMARY="$dir/summary"
export RUNTIME_AUTO_RELEASE_ENABLED=true RUNTIME_RELEASE_PAUSED=false RUNTIME_PUBLICATION_ENABLED=true
export ORIGINAL_CI_RUN_ID=47 ORIGINAL_CI_RUN_ATTEMPT=2 GITHUB_RUN_ATTEMPT=1
cat >gh <<'API'
#!/usr/bin/env bash
set -eu
case "$2" in
graphql)
  echo '{"data":{"repository":{"mergeQueue":{"entries":{"totalCount":0}}}}}' ;;
"repos/$GITHUB_REPOSITORY/git/ref/heads/main") echo "$GITHUB_SHA" ;;
"repos/$GITHUB_REPOSITORY/actions/workflows/ci.yaml/runs?branch=main&event=push&head_sha=$GITHUB_SHA&per_page=1")
  echo '{"workflow_runs":[{"id":47,"status":"completed","conclusion":"success"}]}' ;;
"repos/$GITHUB_REPOSITORY/actions/runs/47")
  jq -n --arg sha "$GITHUB_SHA" '{id:47,run_attempt:2,head_sha:$sha,status:"completed",conclusion:"success"}' ;;
"repos/$GITHUB_REPOSITORY/releases/latest") cat latest ;;
"repos/$GITHUB_REPOSITORY/git/ref/tags/v1.0.0")
  jq -n --arg sha "${TAG_SHA:-$GITHUB_SHA}" '{ref:"refs/tags/v1.0.0",object:{type:"commit",sha:$sha}}' ;;
*) exit 1 ;;
esac
API
cat >curl <<'PLATFORM'
#!/usr/bin/env bash
set -eu
case "${!#}" in
https://api.github.com/repos/devantler-tech/platform/issues/9008)
  echo '{"number":9008,"state":"closed"}' ;;
https://api.github.com/repos/devantler-tech/platform/actions/workflows/*/runs\?per_page=100*)
  echo '{"total_count":0,"workflow_runs":[]}' ;;
*) exit 1 ;;
esac
PLATFORM
printf '#!/bin/sh\necho 0930\n' >./date
chmod +x gh curl date
export PATH="$dir:$PATH"
poll() {
  : >output
  bash "$root/scripts/runtime-release-start.sh" select
  grep -qx 'ci-run-id=47' output
  bash "$root/scripts/runtime-release-start.sh" confirm
  grep -qx 'confirmed-attempt=1' output
}
result() { bash "$root/scripts/runtime-release-result.sh"; }
refuse() {
  if result >log 2>&1; then
    echo 'Missing release passed' >&2
    exit 1
  fi
  grep -q '::error::' log
  grep -q 'retry' summary
}
poll
echo '{}' >latest
refuse
# The next scheduled check checks and confirms the unreleased commit.
RUNTIME_RELEASE_PAUSED=true bash "$root/scripts/runtime-release-start.sh" select
poll
echo '{"tag_name":"v1.0.0","draft":false,"prerelease":false,"published_at":"2026-12-30T00:00:00Z",
  "author":{"login":"botantler-1[bot]","type":"Bot","id":185060876}}' >good
for change in '.draft=true' '.prerelease=true' '.published_at=null' '.author.id=1' '.tag_name="v1.0.0-rc.1"'; do
  jq "$change" good >latest
  refuse
done
cp good latest
TAG_SHA=1111111111111111111111111111111111111111 refuse
result
git tag v1.0.0
: >output
bash "$root/scripts/runtime-release-start.sh" select
[[ ! -s output ]]
echo 'A no-op fails visibly, retries through fresh selection and stops after publication.'

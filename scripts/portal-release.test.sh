#!/usr/bin/env bash
# Exercise the actual release range and issue writer without contacting GitHub.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.github/workflows"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
for caller in auto-release-runtime.yaml release-runtime.yaml; do
  yq -o=json '.jobs' "$caller" | jq -e '
    ."checkout-candidate".needs == "admit" and
    ."checkout-candidate".name == "Checkout" and
    ."checkout-candidate".uses == "$/.github/workflows/check-signed-in-portal.yaml" and
    ."checkout-candidate".permissions == {"actions":"read","contents":"read","packages":"read"} and
    ."checkout-candidate".secrets == null and
    (."checkout-candidate".if | contains("needs.admit.outputs.confirmed-attempt == github.run_attempt")) and
    ."checkout-candidate".with.candidate == true and
    ."checkout-candidate".with."candidate-digest" == "${{ needs.admit.outputs.image-digest }}" and
    .release.needs == ["admit", "checkout-candidate"] and
    (.release.if | contains("needs.checkout-candidate.result == '\''success'\''"))
  ' >/dev/null
done
yq -o=json '.jobs.portal' publish-runtime.yaml | jq -e '
  .needs==["admit","verify"] and .uses=="$/.github/workflows/check-signed-in-portal.yaml" and
  .permissions=={"actions":"read","contents":"read","packages":"read"} and .with.version=="${{ needs.admit.outputs.version }}"
' >/dev/null
yq -o=json '.' check-signed-in-portal.yaml | jq -e '
  .on.workflow_call.inputs.version.type=="string" and .on.workflow_call.inputs.candidate.type=="boolean" and
  .on.workflow_call.inputs."candidate-digest".type=="string" and .jobs.check.needs=="changes" and
  (.jobs.check.if | contains("needs.changes.outputs.portal")) and
  .jobs.check.steps[-1].env.VERSION=="${{ inputs.version }}" and
  .jobs.check.steps[-1].env.DIGEST=="${{ inputs.candidate-digest }}" and
  .jobs.proof.name=="Proof ${{ inputs.candidate-digest }}" and
  .jobs.proof.needs==["changes","check"] and
  .jobs.proof.if=="${{ always() && !cancelled() && inputs.candidate }}" and
  .jobs.proof.steps[0].env=={
    "CHANGES":"${{ needs.changes.result }}",
    "PORTAL":"${{ needs.changes.outputs.portal }}",
    "CHECK":"${{ needs.check.result }}"
  }
' >/dev/null
yq -o=json '.' report-portal-failure.yaml | jq -e '
  (.on|keys)==["schedule"] and .permissions=={} and
  .jobs.report.permissions=={"issues":"write","actions":"read"} and (.jobs.report.steps|length)==1
' >/dev/null
yq -r '.jobs.changes.steps[-1].run' check-signed-in-portal.yaml >"$work/range"
yq -r '.jobs.check.steps[-1].run' check-signed-in-portal.yaml >"$work/walk"
yq -r '.jobs.proof.steps[0].run' check-signed-in-portal.yaml >"$work/proof"
yq -r '.jobs.report.steps[0].run' report-portal-failure.yaml >"$work/report"
cd "$work"
git init -q
git config user.name Fixture
git config user.email test@example.org
git config commit.gpgSign false
export VERSION=1.0.0 GITHUB_REF=refs/tags/v1.0.0 GITHUB_OUTPUT="$work/output" GITHUB_SHA

# Build a history with a server change that is not the final commit of its release.
change() {
  echo changed >>"$1"
  git add "$1"
  git commit -qm change
  GITHUB_SHA="$(git rev-parse HEAD)"
}
range_is() {
  : >"$GITHUB_OUTPUT"
  bash -eo pipefail range
  local actual
  actual="$(<"$GITHUB_OUTPUT")"
  if [[ "$actual" != "$1" ]]; then
    printf 'Release %s expected range output %q, got %q\n' "$VERSION" "$1" "$actual" >&2
    return 1
  fi
}
mkdir server
change README.md
range_is portal=true
git tag v0.9.0
change README.md
range_is ''
change server/main.go
git tag v1.0.0-rc1
git tag identity-9.9.9
change README.md
git tag v1.0.0
range_is portal=true
if VERSION=2.0.0 bash -eo pipefail range; then exit 1; fi
VERSION=1.0.1 GITHUB_REF=refs/tags/v1.0.1
change portal-copy.ts
range_is portal=true
git tag v1.0.1

# The terms change qualifies even when the last commit only edits the README.
mkdir -p src/components/business
change src/components/business/legal-copy.ts
change README.md
git tag v1.0.2
VERSION=1.0.2 GITHUB_REF=refs/tags/v1.0.2 range_is portal=true

# Other copy in the same directory leaves the smoke test off.
change src/components/business/business-copy.ts
git tag v1.0.3
VERSION=1.0.3 GITHUB_REF=refs/tags/v1.0.3 range_is ''

# The candidate checks the same range before a tag exists and never substitutes another image.
(
  mkdir "$work/candidate"
  cd "$work/candidate"
  cp "$work/range" "$work/walk" "$work/proof" .
  git init -q
  git config user.name Fixture
  git config user.email test@example.org
  git config commit.gpgSign false
  digest="sha256:$(printf '%064d' 1)"
  export CANDIDATE=true DIGEST="$digest" VERSION='' GITHUB_REF=refs/heads/main GITHUB_OUTPUT="$PWD/output"
  change README.md
  git tag v1.0.0
  mkdir server
  change server/main.go
  range_is portal=true
  git tag v1.0.1
  change README.md
  range_is ''
  mkdir -p src/components/business
  change src/components/business/legal-copy.ts
  change README.md
  range_is portal=true
  if DIGEST=3.178.0 bash -eo pipefail range; then exit 1; fi
  if GITHUB_SHA="$(git rev-parse HEAD^)" bash -eo pipefail range; then exit 1; fi
  if VERSION=1.0.2 bash -eo pipefail range; then exit 1; fi

  cat >node <<'MOCK'
#!/usr/bin/env bash
set -eu
[[ "$#" == 3 && "$1" == scripts/check-signed-in-portal.mjs && "$2" == --candidate-digest && "$3" == "$DIGEST" ]]
exit "${WALK_RESULT:?}"
MOCK
  chmod +x node
  export GITHUB_STEP_SUMMARY="$PWD/summary"
  PATH="$PWD:$PATH" WALK_RESULT=0 bash -eo pipefail walk
  if PATH="$PWD:$PATH" WALK_RESULT=17 bash -eo pipefail walk; then exit 1; else [[ "$?" == 17 ]]; fi
  grep -q '^Candidate checkout walk: [0-9][0-9]* seconds$' "$GITHUB_STEP_SUMMARY"
  CHANGES=success PORTAL=true CHECK=success bash -eo pipefail proof
  CHANGES=success PORTAL='' CHECK=skipped bash -eo pipefail proof
  if CHANGES=success PORTAL=true CHECK=failure bash -eo pipefail proof; then exit 1; fi
  if CHANGES=success PORTAL=true CHECK=skipped bash -eo pipefail proof; then exit 1; fi
  if CHANGES=failure PORTAL='' CHECK=skipped bash -eo pipefail proof; then exit 1; fi
)

# Reject unrelated runs and issue lookalikes. Update the same issue even after it was closed.
export GITHUB_REPOSITORY=devantler-tech/business-site GITHUB_SERVER_URL=https://github.com
cat >gh <<'MOCK'
#!/usr/bin/env bash
set -eu
case "$*" in
*"publish-runtime.yaml/runs?event=release&per_page=20"*)
  jq -n --arg event "${EVENT:-release}" --arg result "${RESULT:-failure}" --argjson attempt "${CURRENT:-2}" \
    '{workflow_runs:[{event:$event,conclusion:$result,path:".github/workflows/publish-runtime.yaml",
      id:123,run_attempt:$attempt,head_branch:"v1.0.1"}]}'
  ;;
*"issues?state=all"*) cat issues ;;
*"runs/123/attempts/1/jobs"*) echo '{"total_count":0,"jobs":[]}' ;;
*"runs/123/attempts/2/jobs"*) cat attempt-2-jobs ;;
*"api -X POST "* | *"api -X PATCH "*)
  for argument; do
    case "$argument" in
      body=*) printf '%s\n' "${argument#body=}" >body ;;
    esac
  done
  echo "$*" >>writes
  ;;
*) exit 1 ;;
esac
MOCK
chmod +x gh
export PATH="$work:$PATH"
fixture() {
  jq -n --arg author "$1" --arg attempt "$2" '[[{}],[{
    user:{login:$author},title:"Signed-in portal check failed",number:7,state:"closed",
    body:("<!-- portal failure 123 "+$attempt+" -->")
  }]]' >issues
}
publication_is() {
  local actual
  actual="$(sed -n '/^Published /p; /^Publication status /p' body)"
  if [[ "$actual" != "$1" ]]; then
    printf 'Expected publication result in issue body: %s\n' "$1" >&2
    return 1
  fi
}
jq -n '
  def job($name; $conclusion): {name:$name, status:"completed", conclusion:$conclusion, run_attempt:2};
  {total_count:3, jobs:[job("publish"; "success"), job("verify"; "success"),
    job("Portal / Walk the signed-in portal"; "failure")]}
' >complete-jobs
fixture visitor 1
jq 'del(.jobs[2]) | .total_count = 2' complete-jobs >attempt-2-jobs
bash -eo pipefail report
cp complete-jobs attempt-2-jobs
EVENT=pull_request bash -eo pipefail report
CURRENT=1 RESULT=success bash -eo pipefail report
[[ ! -e writes ]]
CURRENT=3 RESULT=success bash -eo pipefail report
grep -q 'POST .*issues .*title=Signed-in portal check failed' writes
grep -q 'v1.0.1' writes
grep -q '/runs/123/attempts/2' writes
publication_is 'Published and independently verified in this attempt.'
fixture 'github-actions[bot]' 1
bash -eo pipefail report
grep -q 'PATCH .*issues/7 -f state=open' writes
fixture 'github-actions[bot]' 2
sed -i 's/Signed-in portal check failed/Investigating the failure/' issues
bash -eo pipefail report
[[ "$(grep -c '^api -X' writes)" == 2 ]]

publication_unknown_after() {
  jq "$1" complete-jobs >attempt-2-jobs
  rm -f body
  bash -eo pipefail report
  publication_is 'Publication status unknown for this attempt.'
}
fixture 'github-actions[bot]' 1
publication_unknown_after 'del(.jobs[0]) | .total_count = 2'
publication_unknown_after 'del(.jobs[1]) | .total_count = 2'
publication_unknown_after '.jobs[1].run_attempt = 1'
publication_unknown_after 'del(.jobs[0].run_attempt)'
publication_unknown_after 'del(.jobs[1].status)'
publication_unknown_after '.jobs[0].status = "in_progress"'
publication_unknown_after '.jobs[0].conclusion = null'
publication_unknown_after '.jobs[1].conclusion = "failure"'
publication_unknown_after '.jobs[0].conclusion = "skipped"'
publication_unknown_after '.jobs += [.jobs[0]] | .total_count += 1'
publication_unknown_after '.total_count += 1'
publication_unknown_after 'del(.total_count)'
echo 'Portal release range, version, publication status and single failure issue passed.'

#!/usr/bin/env bash
# Exercise native run and job evidence without contacting GitHub.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cd "$work"

export GITHUB_REPOSITORY=devantler-tech/business-site GITHUB_SHA=1234567890abcdef1234567890abcdef12345678
export IMAGE_DIGEST=sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
export GH_TOKEN=checkout-proof-fixture-token
cat >gh <<'API'
#!/usr/bin/env bash
set -eu
[[ "$#" == 6 && "$1 $2 $3 $4 $5" == 'api --hostname github.com --method GET' && "$GH_TOKEN" == checkout-proof-fixture-token ]]
prefix=repos/devantler-tech/business-site/actions
query="branch=main&head_sha=$GITHUB_SHA"
case "$6" in
"$prefix/workflows/release-runtime.yaml/runs?$query&event=workflow_dispatch&per_page=100") echo manual >>calls; cat manual ;;
"$prefix/workflows/auto-release-runtime.yaml/runs?$query&event=schedule&per_page=100") echo scheduled >>calls; cat scheduled ;;
"$prefix/runs/123/attempts/2/jobs?per_page=100")
  echo 'jobs 123 2' >>calls
  if [[ "${LOOKUP_FAILURE:-}" == true ]]; then
    echo 'private API error fixture' >&2
    exit 1
  fi
  cat manual-jobs
  ;;
"$prefix/runs/456/attempts/3/jobs?per_page=100") echo 'jobs 456 3' >>calls; cat scheduled-jobs ;;
*) exit 1 ;;
esac
API
chmod +x gh
export PATH="$work:$PATH"

jq -n --arg repo "$GITHUB_REPOSITORY" --arg sha "$GITHUB_SHA" '{total_count:1, workflow_runs:[{
  id:123, run_attempt:2, head_sha:$sha, head_branch:"main", repository:{full_name:$repo}, head_repository:{full_name:$repo},
  path:".github/workflows/release-runtime.yaml", event:"workflow_dispatch", status:"completed", conclusion:"success"
}]}' >good-manual
jq '.workflow_runs[0] |= (.id=456 | .run_attempt=3 | .path=".github/workflows/auto-release-runtime.yaml" | .event="schedule")' good-manual >good-scheduled
jq -n --arg sha "$GITHUB_SHA" --arg name "Checkout / Proof $IMAGE_DIGEST" '{total_count:1, jobs:[{
  id:1234, run_id:123, run_attempt:2, head_sha:$sha, name:$name, status:"completed", conclusion:"success"
}]}' >good-manual-jobs
jq '.jobs[0] |= (.id=4567 | .run_id=456 | .run_attempt=3)' good-manual-jobs >good-scheduled-jobs
printf '%s\n' '{"total_count":0,"workflow_runs":[]}' >no-runs
cp good-manual manual
cp good-manual-jobs manual-jobs
cp good-scheduled-jobs scheduled-jobs
cp no-runs scheduled

verify() {
  : >calls
  bash "$root/scripts/require-checkout-proof.sh" >stdout 2>stderr
}
accept() {
  verify
  [[ "$(<stdout)" == 'Checkout proof verified for the admitted image.' && ! -s stderr ]]
}
refuse() {
  local expected=$1
  if verify; then
    printf 'Expected proof refusal for %s\n' "$expected" >&2
    exit 1
  fi
  [[ ! -s stdout && "$(<stderr)" == "checkout proof: refused $expected" ]]
}

accept
[[ "$(<calls)" == $'manual\njobs 123 2' ]]
jq '.total_count=101 | .workflow_runs[0] as $run |
  .workflow_runs += [range(500;599) as $id | $run | .id=$id | .status="in_progress" | .conclusion=null]' good-manual >manual
accept
[[ "$(<calls)" == $'manual\njobs 123 2' ]]
cp no-runs manual
cp good-scheduled scheduled
accept
[[ "$(<calls)" == $'manual\nscheduled\njobs 456 3' ]]
cp good-manual manual
cp no-runs scheduled

for mutation in '.head_sha="aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"' '.head_branch="feature"' \
  '.repository.full_name="unrelated/project"' '.head_repository.full_name="unrelated/project"' \
  '.path=".github/workflows/unrelated.yaml"' '.event="schedule"' '.id="123/other"' '.run_attempt=null'; do
  jq ".workflow_runs[0] |= ($mutation)" good-manual >manual
  refuse 'incomplete or mismatched run inventory'
  [[ "$(<calls)" == manual ]]
done
for mutation in '.status="in_progress" | .conclusion=null' '.conclusion="failure"'; do
  jq ".workflow_runs[0] |= ($mutation)" good-manual >manual
  refuse 'no successful checkout job for this source and image'
  [[ "$(<calls)" == $'manual\nscheduled' ]]
done
jq '.total_count += 1' good-manual >manual
refuse 'incomplete or mismatched run inventory'
printf '{}\n{}\n' >manual
refuse 'incomplete or mismatched run inventory'
cp good-manual manual

for mutation in '.name = (.name[0:-1] + "0")' '.name = ("unrelated / " + .name)' \
  '.head_sha="aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"' '.run_id=456' '.run_attempt=1' \
  'del(.run_attempt)' '.status="in_progress"' '.conclusion="failure"' '.conclusion="skipped"'; do
  jq ".jobs[0] |= ($mutation)" good-manual-jobs >manual-jobs
  refuse 'no successful checkout job for this source and image'
  [[ "$(<calls)" == $'manual\njobs 123 2\nscheduled' ]]
done
jq '.jobs += .jobs | .total_count += 1' good-manual-jobs >manual-jobs
refuse 'no successful checkout job for this source and image'
jq '.total_count += 1' good-manual-jobs >manual-jobs
refuse 'incomplete job inventory'
printf '%s\n' 'not JSON' >manual-jobs
refuse 'incomplete job inventory'
cp good-manual-jobs manual-jobs
LOOKUP_FAILURE=true refuse 'GitHub Actions lookup'

GITHUB_REPOSITORY=other/project refuse 'source, image or authentication context'
[[ ! -s calls ]]
GITHUB_SHA=not-a-sha refuse 'source, image or authentication context'
[[ ! -s calls ]]
IMAGE_DIGEST=sha256:abc refuse 'source, image or authentication context'
[[ ! -s calls ]]
GH_TOKEN='' refuse 'source, image or authentication context'
[[ ! -s calls ]]
printf 'Checkout proof accepts only the completed native job for the exact source and image.\n'

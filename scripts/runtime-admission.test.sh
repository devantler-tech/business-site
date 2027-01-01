#!/usr/bin/env bash
# Exercise scheduled admission with a real policy commit, archive and receipt reader.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
dir="$(mktemp -d)"
trap 'rm -rf "$dir"' EXIT
go -C "$root/server" build -o "$dir/runtime-receipt" ./cmd/runtime-receipt
cd "$dir"
git init -q
mkdir .github
printf 'enabled\n' >.github/runtime-publication
git add .github/runtime-publication
git -c user.name=Fixture -c user.email=release@example.invalid -c commit.gpgsign=false commit -qm 'Enable publication'
source="$(git rev-parse HEAD)"
repo=devantler-tech/business-site
other=1212121212121212121212121212121212121212

for name in attestation provenance runtime signature; do printf '{}\n' >"$name.json"; done
jq -n --arg repo "$repo" --arg sha "$source" '{
  repository:$repo, sourceRevision:$sha, workflowRevision:$sha,
  signerIdentity:("https://github.com/"+$repo+"/.github/workflows/ci.yaml@refs/heads/main"),
  ciRunId:"71", ciRunAttempt:"1", publicationRunId:"71", publicationRunAttempt:"1",
  publicProfile:"production-template", publicDigest:("c"*64), image:("ghcr.io/"+$repo+"@sha256:"+("d"*64))
}' >receipt.json
zip -q release.zip ./*.json
jq -n --arg sha "$source" --arg digest "$(shasum -a 256 release.zip | cut -d' ' -f1)" '{
  name:"business-site-container-publication", id:91, digest:("sha256:"+$digest), size_in_bytes:2000, expired:false,
  workflow_run:{head_branch:"main", head_sha:$sha, id:71, repository_id:1409101115, head_repository_id:1409101115}
}' >artifact.json
jq -n --arg sha "$source" --arg repo "$repo" '{
  repository:{full_name:$repo}, head_repository:{full_name:$repo}, path:".github/workflows/ci.yaml",
  head_sha:$sha, head_branch:"main", event:"push", id:71, run_attempt:1, status:"completed", conclusion:"success"
}' >run.json
printf '{}\n' >event.json

# Keep the list and receipt valid even if GitHub's direct reads contradict them.
cat >gh <<'API'
#!/usr/bin/env bash
set -euo pipefail
[[ "$*" == "api --hostname github.com repos/$GITHUB_REPOSITORY/"* ]] || exit 1
case "${4#repos/"$GITHUB_REPOSITORY"/}" in
git/ref/heads/main)
  jq -n --arg tip "${TIP:-$GITHUB_SHA}" '{ref:"refs/heads/main", object:{type:"commit", sha:$tip}}' ;;
"compare/$GITHUB_SHA...${TIP:-}")
  jq -n --arg status "${RELATION:-diverged}" --arg base "${BASE:-$GITHUB_SHA}" \
    '{status:$status, merge_base_commit:{sha:$base}}' ;;
"commits/$GITHUB_SHA")
  jq -n --arg sha "$GITHUB_SHA" --argjson ok "${SIGNED:-true}" '{sha:$sha, commit:{verification:{verified:$ok}}}' ;;
'actions/workflows/ci.yaml/runs?branch=main&event=push&per_page=100')
  jq '{workflow_runs:[.], total_count:1}' run.json ;;
actions/runs/71)
  if [[ -s downloaded ]]; then jq "${AFTER:-.}" run.json; else jq "${BEFORE:-.}" run.json; fi ;;
actions/runs/71/attempts/1) jq "${ATTEMPT:-.}" run.json ;;
'actions/runs/71/artifacts?per_page=100') jq '{artifacts:[.], total_count:1}' artifact.json ;;
actions/artifacts/91/zip) echo yes >downloaded; cat release.zip ;;
actions/artifacts/91) cat artifact.json ;;
*) exit 1 ;;
esac
API
chmod +x gh

# Every case starts with a clean output file and the same successful run in the list.
admit() {
  : >output
  : >downloaded
  env -i PATH="$dir:$PATH" RUNNER_TEMP="$dir" GITHUB_REPOSITORY="$repo" GITHUB_EVENT_NAME=schedule \
    GITHUB_REF=refs/heads/main GITHUB_SHA="$source" GITHUB_EVENT_PATH="$dir/event.json" GITHUB_OUTPUT="$dir/output" \
    RELEASE_MODE=release RUNTIME_PUBLICATION_ENABLED=true RUNTIME_AUTO_RELEASE_ENABLED=true EXPECTED_CI_RUN_ID=71 \
    "$@" bash "$root/scripts/admit-runtime-release.sh"
}

# A refusal must stop downstream jobs even when it comes after the download.
reject() {
  if admit "$@" 2>error || [[ -s output ]]; then
    echo "Unsafe scheduled admission for $*" >&2
    exit 1
  fi
  if [[ "$1" != AFTER=* && -s downloaded ]]; then
    echo "Downloaded an archive for $*" >&2
    exit 1
  fi
}

admit
grep -qx 'ci-run-id=71' output
reject GITHUB_REF=refs/heads/other
reject RUNTIME_AUTO_RELEASE_ENABLED=
reject RUNTIME_RELEASE_PAUSED=true
reject TIP="$other"
reject TIP="$other" RELATION=behind
reject TIP="$other" RELATION=ahead BASE="$other"
reject TIP=main RELATION=ahead
reject SIGNED=false
reject EXPECTED_CI_RUN_ID=72
reject EXPECTED_CI_RUN_ID=
reject BEFORE=".head_sha=\"$other\""
reject 'BEFORE=.id=72'
reject 'BEFORE=.head_branch="other"'
reject 'BEFORE=.event="pull_request"'
reject 'BEFORE=.path="other.yaml"'
reject 'BEFORE=.conclusion="cancelled"'
reject 'BEFORE=.conclusion="failure"'
reject 'BEFORE=.status="in_progress"'
reject 'ATTEMPT=.conclusion="cancelled"'
reject 'AFTER=.conclusion="cancelled"'
[[ -s downloaded ]]
admit RUNTIME_RELEASE_PAUSED=false
grep -qx "source=$source" output
# Another change landed while the selector waited for this commit's CI.
admit TIP="$other" RELATION=ahead
grep -qx "source=$source" output
echo 'Scheduled admission passed, including a cancellation during download.'

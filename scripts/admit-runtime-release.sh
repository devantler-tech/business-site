#!/usr/bin/env bash
# Read-only source/API/archive admission. Signature verification is a separate required step.
set -euo pipefail
export LC_ALL=C
readonly repo=devantler-tech/business-site
# Either botantler App may publish: the GitHub token broker (devantler-tech/monorepo ADR 0020)
# mints each release token from whichever App has more rate limit left. Each login is pinned
# to its own numeric id, so a look-alike login or a borrowed id is refused.
readonly release_publishers='[{"login":"botantler-1[bot]","id":185060876},{"login":"botantler-2[bot]","id":296234498}]'
# Refuse admission without writing reusable-job outputs or disclosing untrusted payloads.
fail() {
  printf 'runtime release: refused %s\n' "$1" >&2
  exit 1
}
[[ "${GITHUB_REPOSITORY:-}" == "$repo" && "${GITHUB_SHA:-}" =~ ^[0-9a-f]{40}$ ]] || fail 'source context'
readonly source=$GITHUB_SHA
[[ "$(git rev-parse --verify HEAD 2>/dev/null)" == "$source" ]] || fail 'frozen source checkout'
[[ -f "${GITHUB_EVENT_PATH:-}" && -n "${GITHUB_OUTPUT:-}" && -d "${RUNNER_TEMP:-}" ]] || fail 'workflow files'
[[ -f "$RUNNER_TEMP/runtime-receipt" && -x "$RUNNER_TEMP/runtime-receipt" ]] || fail 'compiled receipt reader'
event=${GITHUB_EVENT_NAME:-}
mode=${RELEASE_MODE:-}
[[ "$mode" == release || "$mode" == dry-run ]] || fail 'release mode'
if [[ "$mode" == release ]]; then
  [[ "${RUNTIME_PUBLICATION_ENABLED:-}" == true ]] || fail 'runtime publication disabled in repository'
  readonly policy=.github/runtime-publication
  entry="$(git ls-tree "$source" -- "$policy" 2>/dev/null)" || fail 'runtime publication policy'
  [[ "$entry" == '100644 blob '* ]] || fail 'runtime publication policy'
  git cat-file blob "$source:$policy" 2>/dev/null | cmp -s - <(printf 'enabled\n') ||
    fail 'runtime publication disabled'
fi
work="$(mktemp -d "$RUNNER_TEMP/runtime-admission.XXXXXX")"
trap 'rm -rf "$work"' EXIT
jq -se 'length==1 and (.[0]|type)=="object"' "$GITHUB_EVENT_PATH" >/dev/null || fail 'event document'
# Read one bounded JSON object from fixed public API destinations, never an event-selected URL.
read_json() {
  (
    ulimit -f 8192
    gh api --hostname github.com "repos/$repo/$1" >"$2"
  ) 2>/dev/null || fail 'API read'
  jq -se 'length==1 and (.[0]|type)=="object"' "$2" >/dev/null || fail 'API document'
}
# Admit bounded, nonzero decimal identifiers before interpolation into API paths.
positive_id() { [[ "$1" =~ ^[1-9][0-9]{0,14}$ ]]; }
version=''
tag=''
release_id=''
release_publisher=''
release_publisher_id=''
case "$event" in
schedule)
  [[ "$mode" == release && "${GITHUB_REF:-}" == refs/heads/main ]] || fail 'scheduled main context'
  [[ "${RUNTIME_AUTO_RELEASE_ENABLED:-}" == true && "${RUNTIME_RELEASE_PAUSED:-false}" == false ]] ||
    fail 'automatic release disabled or paused'
  positive_id "${EXPECTED_CI_RUN_ID:-}" || fail 'scheduled CI identity'
  read_json 'git/ref/heads/main' "$work/main.json"
  tip="$(jq -er 'select(.ref=="refs/heads/main" and .object.type=="commit") | .object.sha |
    select(test("^[0-9a-f]{40}$"))' "$work/main.json")" || fail 'main reference'
  # The selector may have waited for this commit's CI while main moved on.
  if [[ "$tip" != "$source" ]]; then
    read_json "compare/$source...$tip" "$work/compare.json"
    jq -e --arg source "$source" '
      .status=="ahead" and .merge_base_commit.sha==$source
    ' "$work/compare.json" >/dev/null || fail 'scheduled source is no longer on main'
  fi
  ;;
workflow_dispatch)
  [[ "${GITHUB_REF:-}" == refs/heads/main ]] || fail 'manual main context'
  if [[ "$mode" == release ]]; then
    jq -e --arg source "$source" '.inputs.mode=="release" and .inputs.expected_source==$source' \
      "$GITHUB_EVENT_PATH" >/dev/null || fail 'exact release source confirmation'
  fi
  ;;
release)
  [[ "$mode" == release ]] || fail 'release mode'
  tag=${GITHUB_REF#refs/tags/}
  [[ "${GITHUB_REF:-}" == refs/tags/* && "$tag" =~ ^v(0|[1-9][0-9]{0,14})\.(0|[1-9][0-9]{0,14})\.(0|[1-9][0-9]{0,14})$ ]] || fail 'stable semantic-version tag'
  version=${tag#v}
  # One accepted App both authored and published the release.
  jq -e --arg tag "$tag" --argjson publishers "$release_publishers" '
    .action=="published" and .release.tag_name==$tag and .release.draft==false and
    .release.prerelease==false and (.release.published_at|type)=="string" and
    all([.sender,.release.author][]; .type=="Bot" and ({id,login} as $who | any($publishers[]; .==$who))) and
    .sender.id==.release.author.id and .sender.login==.release.author.login
  ' "$GITHUB_EVENT_PATH" >/dev/null || fail 'published stable App release'
  release_id="$(jq -er '.release.id|tostring' "$GITHUB_EVENT_PATH")"
  positive_id "$release_id" || fail 'release identity'
  # Bind every later release read to the App that published this release.
  release_publisher="$(jq -er '.release.author.login' "$GITHUB_EVENT_PATH")"
  release_publisher_id="$(jq -er '.release.author.id|tostring' "$GITHUB_EVENT_PATH")"
  positive_id "$release_publisher_id" || fail 'release publisher identity'
  read_json "releases/$release_id" "$work/release-before.json"
  jq -e --arg tag "$tag" --argjson id "$release_id" --arg publisher "$release_publisher" --argjson publisher_id "$release_publisher_id" '
    .id==$id and .tag_name==$tag and .draft==false and .prerelease==false and (.published_at|type)=="string" and
    .author.id==$publisher_id and .author.login==$publisher and .author.type=="Bot"
  ' "$work/release-before.json" >/dev/null || fail 'current release identity'
  ;;
*) fail 'event is not admitted' ;;
esac

read_json "commits/$source" "$work/source.json"
jq -e --arg source "$source" '.sha==$source and .commit.verification.verified==true' \
  "$work/source.json" >/dev/null || fail 'signed source'

# Resolve the current tag through at most five annotated objects to the exact caller source.
check_tag() {
  local destination=$1 oid kind depth=0
  read_json "git/ref/tags/$tag" "$destination"
  jq -e --arg ref "refs/tags/$tag" '.ref==$ref' "$destination" >/dev/null || fail 'tag ref'
  oid="$(jq -er '.object.sha' "$destination")"
  kind="$(jq -er '.object.type' "$destination")"
  while [[ "$kind" == tag && "$depth" -lt 5 ]]; do
    [[ "$oid" =~ ^[0-9a-f]{40}$ ]] || fail 'tag object identity'
    read_json "git/tags/$oid" "$work/tag-object.json"
    jq -e --arg sha "$oid" '.sha==$sha' "$work/tag-object.json" >/dev/null || fail 'tag object mismatch'
    oid="$(jq -er '.object.sha' "$work/tag-object.json")"
    kind="$(jq -er '.object.type' "$work/tag-object.json")"
    depth=$((depth + 1))
  done
  [[ "$kind" == commit && "$oid" == "$source" ]] || fail 'tag source differs from caller'
}
[[ -z "$tag" ]] || check_tag "$work/tag-before.json"
# Scope the bounded inventory to main pushes of the original workflow. Match
# source locally and include failed runs so the latest attempt governs admission.
read_json 'actions/workflows/ci.yaml/runs?branch=main&event=push&per_page=100' "$work/runs.json"
jq -e '(.workflow_runs|type)=="array" and (.workflow_runs|length)>0 and (.workflow_runs|length)<=100 and
    ([.workflow_runs[].id]|unique|length)==(.workflow_runs|length) and
    ([.workflow_runs[].id]==([.workflow_runs[].id]|sort|reverse))' "$work/runs.json" >/dev/null || fail 'bounded CI inventory'
run="$(jq -er --arg source "$source" '[.workflow_runs[]|select(.head_sha==$source and .head_branch=="main" and .event=="push" and .path==".github/workflows/ci.yaml")]|max_by(.id)|.id|select(.!=null)|tostring' "$work/runs.json")" || fail 'no original main CI in window'
positive_id "$run" || fail 'original CI identity'
if [[ "$event" == schedule ]]; then
  [[ "$run" == "$EXPECTED_CI_RUN_ID" ]] || fail 'scheduled CI differs from original main CI'
fi
read_json "actions/runs/$run" "$work/run-before.json"
attempt="$(jq -er '.run_attempt|tostring' "$work/run-before.json")"
[[ "$attempt" =~ ^[1-9][0-9]{0,5}$ ]] || fail 'current CI attempt'
# Match a complete current/attempt response to the selected successful original main build.
check_run() {
  local verdict
  verdict="$(jq -er --arg source "$source" --arg repo "$repo" --argjson run "$run" --argjson attempt "$attempt" '
    select(.id==$run and .run_attempt==$attempt and .repository.full_name==$repo and .head_repository.full_name==$repo and
      .head_sha==$source and .head_branch=="main" and .path==".github/workflows/ci.yaml" and .event=="push") |
    if .status=="completed" and .conclusion=="success" then "success"
    elif (.status|IN("requested","waiting","pending","queued","in_progress")) and has("conclusion") and .conclusion==null then "pending"
    elif .status=="completed" and (.conclusion|IN("failure","cancelled","timed_out","startup_failure","action_required","skipped","neutral","stale")) then "failed"
    else "invalid" end
  ' "$1" 2>/dev/null)" || fail 'original CI source or attempt'
  case "$verdict" in
  success) return 0 ;;
  pending) fail "early release. Wait for main CI to pass: https://github.com/$repo/actions/runs/$run" ;;
  failed) fail "release because main CI did not pass: https://github.com/$repo/actions/runs/$run" ;;
  *) fail 'original CI status or conclusion' ;;
  esac
}
check_run "$work/run-before.json"
read_json "actions/runs/$run/attempts/$attempt" "$work/attempt.json"
check_run "$work/attempt.json"
read_json "actions/runs/$run/artifacts?per_page=100" "$work/artifacts.json"
jq -e '(.artifacts|type)=="array" and (.artifacts|length)==.total_count and .total_count<=100' "$work/artifacts.json" >/dev/null || fail 'complete artifact inventory'
jq -ce --arg source "$source" --argjson run "$run" '
  [.artifacts[]|select(.name=="business-site-container-publication")]|select(length==1)|.[0]|
  select(.expired==false and (.size_in_bytes|type)=="number" and .size_in_bytes>0 and .size_in_bytes<=4194304 and
    (.id|type)=="number" and (.id|tostring|test("^[1-9][0-9]{0,14}$")) and
    (.digest|type)=="string" and (.digest|test("^sha256:[0-9a-f]{64}$")) and
    .workflow_run.id==$run and .workflow_run.head_sha==$source and .workflow_run.head_branch=="main" and
    .workflow_run.repository_id==1409101115 and .workflow_run.head_repository_id==1409101115)
' "$work/artifacts.json" >"$work/artifact-before.json" || fail 'unique source-bound archive metadata'
artifact="$(jq -er .id "$work/artifact-before.json")"
digest="$(jq -er '.digest|ltrimstr("sha256:")' "$work/artifact-before.json")"
(
  ulimit -f 8192
  gh api --hostname github.com "repos/$repo/actions/artifacts/$artifact/zip" >"$work/publication.zip"
) 2>/dev/null || fail 'bounded archive download'
"$RUNNER_TEMP/runtime-receipt" --archive "$work/publication.zip" --sha256 "$digest" \
  --source "$source" --run "$run" --attempt "$attempt" --artifact "$artifact" >"$work/receipt.json" || fail 'archive admission'
read_json "actions/runs/$run" "$work/run-after.json"
check_run "$work/run-after.json"
read_json "actions/artifacts/$artifact" "$work/artifact-after.json"
jq -e --slurpfile before "$work/artifact-before.json" '.expired==false and
  ([.id,.name,.digest,.size_in_bytes,.workflow_run]==[$before[0].id,$before[0].name,$before[0].digest,$before[0].size_in_bytes,$before[0].workflow_run])
' "$work/artifact-after.json" >/dev/null || fail 'artifact changed during admission'
if [[ -n "$tag" ]]; then
  check_tag "$work/tag-after.json"
  cmp -s "$work/tag-before.json" "$work/tag-after.json" || fail 'tag changed during admission'
  read_json "releases/$release_id" "$work/release-after.json"
  jq -e --slurpfile before "$work/release-before.json" '
    [.id,.tag_name,.draft,.prerelease,.published_at,.author.id,.author.login,.author.type]==
      ($before[0]|[.id,.tag_name,.draft,.prerelease,.published_at,.author.id,.author.login,.author.type])
  ' "$work/release-after.json" >/dev/null || fail 'release changed during admission'
fi
{
  printf 'source=%s\nci-run-id=%s\nci-run-attempt=%s\n' "$source" "$run" "$attempt"
  printf 'image-digest=%s\npublic-digest=%s\nversion=%s\n' \
    "$(jq -er '.image|split("@")[1]' "$work/receipt.json")" "$(jq -er .publicDigest "$work/receipt.json")" "$version"
} >>"$GITHUB_OUTPUT"

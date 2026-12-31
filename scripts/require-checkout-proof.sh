#!/usr/bin/env bash
# Require the native checkout job for the source and image admitted by the publisher.
set -euo pipefail
export LC_ALL=C
readonly repo=devantler-tech/business-site

fail() {
  printf 'checkout proof: refused %s\n' "$1" >&2
  exit 1
}

[[ $# == 0 && "${GITHUB_REPOSITORY:-}" == "$repo" && "${GITHUB_SHA:-}" =~ ^[0-9a-f]{40}$ &&
  "${IMAGE_DIGEST:-}" =~ ^sha256:[0-9a-f]{64}$ && -n "${GH_TOKEN:-}" ]] || fail 'source, image or authentication context'
readonly proof_name="Checkout / Proof $IMAGE_DIGEST"
readonly deadline=$((SECONDS + 60))
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# Bound both elapsed time and response size. All reads use the GitHub host,
# and no response can supply an endpoint or a credential.
read_api() {
  local endpoint=$1 destination=$2 remaining=$((deadline - SECONDS))
  ((remaining > 0)) || fail 'lookup timed out'
  (
    ulimit -f 8192 || exit 1
    timeout --kill-after=1s "$((remaining < 10 ? remaining : 10))s" \
      gh api --hostname github.com --method GET "repos/$repo/$endpoint" >"$destination"
  ) 2>/dev/null || fail 'GitHub Actions lookup'
}

find_proof() {
  local workflow=$1 event=$2 candidates run attempt proven
  read_api "actions/workflows/$workflow/runs?branch=main&head_sha=$GITHUB_SHA&event=$event&per_page=100" "$work/runs.json"
  # Verify the bounded first page and each returned run's source before using
  # its identifiers. A full page can prove a match even when older runs exist.
  candidates="$(jq -ers --arg repo "$repo" --arg source "$GITHUB_SHA" \
    --arg path ".github/workflows/$workflow" --arg event "$event" '
    def positive_id: type=="number" and .>0 and .<=999999999999999 and .==floor;
    select(length==1) | .[0] | .workflow_runs as $runs
    | select(($runs|type)=="array" and ($runs|length)<=100
      and (.total_count|type)=="number" and .total_count==(.total_count|floor)
      and (($runs|length)==.total_count or (($runs|length)==100 and .total_count>100))
      and ([$runs[].id]|unique|length)==($runs|length)
      and all($runs[];
        (.id|positive_id) and (.run_attempt|positive_id and .<=999999) and
        .repository.full_name==$repo and .head_repository.full_name==$repo and
        .head_sha==$source and .head_branch=="main" and .path==$path and .event==$event
        and (.status|type)=="string" and has("conclusion")))
    | [$runs[] | select(.status=="completed" and .conclusion=="success")]
    | sort_by(-.id) | map([.id, .run_attempt] | @tsv) | join("\n")
  ' "$work/runs.json" 2>/dev/null)" || fail 'incomplete or mismatched run inventory'
  [[ -n "$candidates" ]] || return 1

  while IFS=$'\t' read -r run attempt; do
    [[ "$run" =~ ^[1-9][0-9]{0,14}$ && "$attempt" =~ ^[1-9][0-9]{0,5}$ ]] || fail 'run attempt identity'
    read_api "actions/runs/$run/attempts/$attempt/jobs?per_page=100" "$work/jobs.json"
    proven="$(jq -ers --arg name "$proof_name" --arg source "$GITHUB_SHA" --argjson run "$run" --argjson attempt "$attempt" '
      select(length==1) | .[0] | .jobs as $jobs
      | select(($jobs|type)=="array" and .total_count==($jobs|length) and .total_count<=100
        and all($jobs[]; (.name|type)=="string"))
      | [$jobs[] | select(.name==$name)]
      | (length==1 and (.[0] | .status=="completed" and .conclusion=="success" and
        .head_sha==$source and .run_id==$run and .run_attempt==$attempt)) | tostring
    ' "$work/jobs.json" 2>/dev/null)" || fail 'incomplete job inventory'
    if [[ "$proven" == true ]]; then
      return 0
    fi
  done <<<"$candidates"
  return 1
}

if find_proof release-runtime.yaml workflow_dispatch || find_proof auto-release-runtime.yaml schedule; then
  printf 'Checkout proof verified for the admitted image.\n'
else
  fail 'no successful checkout job for this source and image'
fi

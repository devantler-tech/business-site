#!/usr/bin/env bash
# Read the exact tested trees and elapsed required-check time for one merged pull request.
# cspell:words fromdateiso getline
set -euo pipefail
shopt -s inherit_errexit

repo=devantler-tech/business-site
if [[ $# != 3 || ! $1 =~ ^[1-9][0-9]*$ || ! $2 =~ ^[1-9][0-9]*$ || ! $3 =~ ^[1-9][0-9]*$ ]]; then
  printf 'Usage: %s PULL_REQUEST PR_CI_RUN QUEUE_CI_RUN\n' "${0##*/}" >&2
  exit 2
fi

pull=$(gh api "repos/$repo/pulls/$1")
head=$(jq -er 'select(.merged == true and .base.ref == "main") | .head.sha | select(test("^[0-9a-f]{40}$"))' <<<"$pull")
merged=$(jq -er '.merge_commit_sha | select(test("^[0-9a-f]{40}$"))' <<<"$pull")

read_run() {
  local run=$1 event=$2 source=$3 metadata jobs job checkout revision started finished tree
  metadata=$(gh api "repos/$repo/actions/runs/$run")
  started=$(jq -er --arg repo "$repo" --arg event "$event" --arg source "$source" '
    select(.repository.full_name == $repo and .path == ".github/workflows/ci.yaml" and
      .event == $event and .head_sha == $source and .status == "completed" and .conclusion == "success")
    | .run_started_at | fromdateiso8601' <<<"$metadata")
  jobs=$(gh api --paginate --slurp "repos/$repo/actions/runs/$run/jobs")
  job=$(jq -er '[.[].jobs[] | select(.name == "test-portal-identity" and .conclusion == "success")]
    | select(length == 1) | .[0].id | select(type == "number")' <<<"$jobs")
  finished=$(jq -er '[.[].jobs[] | select(.name == "CI - Required Checks" and .conclusion == "success")]
    | select(length == 1) | .[0].completed_at | fromdateiso8601' <<<"$jobs")
  [[ $finished -ge $started ]]

  checkout=$(gh run view "$run" --repo "$repo" --job "$job" --log | awk '
    /git log -1 --format=%H/ {
      if (getline > 0 && length($NF) == 40 && $NF ~ /^[0-9a-f]+$/) { sha = $NF; count++ }
    }
    END { if (count != 1) exit 1; print sha }
  ')
  revision=$(gh api "repos/$repo/commits/$checkout")
  tree=$(jq -er --arg checkout "$checkout" --arg source "$source" --arg event "$event" '
    select(.sha == $checkout and (if $event == "merge_group" then
      .sha == $source and .commit.verification.verified == true
    else (.sha == $source or any(.parents[]; .sha == $source)) end))
    | .commit.tree.sha | select(test("^[0-9a-f]{40}$"))' <<<"$revision")
  printf '%s %s %s\n' "$checkout" "$tree" "$((finished - started))"
}

pr_receipt=$(read_run "$2" pull_request "$head")
queue_receipt=$(read_run "$3" merge_group "$merged")
read -r pr_checkout pr_tree pr_elapsed <<<"$pr_receipt"
read -r queue_checkout queue_tree queue_elapsed <<<"$queue_receipt"
printf 'Pull request checkout %s tree %s required check %ss\n' "$pr_checkout" "$pr_tree" "$pr_elapsed"
printf 'Merge queue checkout %s tree %s required check %ss\n' "$queue_checkout" "$queue_tree" "$queue_elapsed"
if [[ $pr_tree == "$queue_tree" ]]; then
  printf 'The checked trees match.\n'
else
  printf 'The checked trees differ.\n'
fi

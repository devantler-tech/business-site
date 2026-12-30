#!/usr/bin/env bash
# The callers serialize releases through this readback. The automatic job
# creates a lightweight tag at the admitted SHA, without a separate tag push.
set -euo pipefail
repo=devantler-tech/business-site
[[ "$GITHUB_REPOSITORY" == "$repo" && "$GITHUB_REF" == refs/heads/main && "$GITHUB_SHA" =~ ^[0-9a-f]{40}$ ]]
check_release() {
  local tag
  tag="$(gh api "repos/$repo/releases/latest" | jq -er '
    select(.draft==false and .prerelease==false and (.published_at|type)=="string" and
      .author.type=="Bot" and ((.author.id==185060876 and .author.login=="botantler-1[bot]") or
        (.author.id==296234498 and .author.login=="botantler-2[bot]"))) |
    .tag_name | select(test("^v(0|[1-9][0-9]{0,14})(\\.(0|[1-9][0-9]{0,14})){2}$"))
  ')" || return 1
  gh api "repos/$repo/git/ref/tags/$tag" |
    jq -e --arg tag "$tag" --arg sha "$GITHUB_SHA" '
      .ref==("refs/tags/"+$tag) and .object.type=="commit" and .object.sha==$sha
    ' >/dev/null || return 1
  echo "Confirmed $tag at $GITHUB_SHA."
}

if ! check_release; then
  message="No published stable release confirmed for admitted commit $GITHUB_SHA. The next eligible poll will retry with fresh CI and signature checks."
  echo "::error::$message"
  echo "$message" >>"$GITHUB_STEP_SUMMARY"
  exit 1
fi

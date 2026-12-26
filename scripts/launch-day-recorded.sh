#!/usr/bin/env bash
# Say whether an earlier launch day check already recorded a success on the launch issue.
# Prints true or false. If the comments cannot be read, it fails instead of guessing.
set -euo pipefail
repository="${GITHUB_REPOSITORY:-devantler-tech/business-site}"
# Only the workflow's own comments count: anybody can write the marker in a public issue.
count="$(gh api --paginate "repos/$repository/issues/1495/comments?per_page=100" \
  --jq '.[] | select(.user.login == "github-actions[bot]" and (.body | contains("<!-- launch-day-check: success -->"))) | .id' | wc -l)"
if ((count > 0)); then echo true; else echo false; fi

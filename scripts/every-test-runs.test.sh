#!/usr/bin/env bash
# Every test in scripts/ must be started by a workflow, a package script or another script.
# Twelve of them had not run for two months, and nothing said so (#1816).
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
missing=()
for file in scripts/*.test.*; do
  # A mention in a comment, or in the test itself, starts nothing.
  git grep -hF "${file##*/}" -- .github/workflows package.json web/package.json 'scripts/*.sh' ":!$file" |
    grep -vE '^[[:space:]]*#' >/dev/null || missing+=("$file")
done
((${#missing[@]} == 0)) || {
  printf 'No workflow or script starts this test: %s\n' "${missing[@]}" >&2
  exit 1
}
echo 'Every test in scripts/ is started.'

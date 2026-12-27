#!/usr/bin/env bash
set -euo pipefail
export LC_ALL=C

# Both checkers share one allowlist. MegaLinter handles all other links, and
# the required portal quality job checks these records with a read-only token.
readonly github_record='^https://api\.github\.com/repos/(devantler-tech/(business-site|monorepo)/(issues|pulls)/[1-9][0-9]*|justinas/nosurf/security-advisories/GHSA-[a-z0-9]{4}-[a-z0-9]{4}-[a-z0-9]{4})$'
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
readonly root
# The shared lint workflow puts a program with Lychee's name here. It warns about a site that
# does not answer, and still fails for a link that is wrong.
readonly tolerant="${LINK_CHECK_WRAPPER:-/github/runner_temp/tolerate-unavailable-sites}"
case "${1:-}" in
-h | --help | -V | --version) exec lychee "$@" ;;
esac

work="$(mktemp -d)"
trap 'rm -rf -- "$work"' EXIT
unset PORTAL_LINK_TEST_BINARY
# Lychee starts a separate preprocessor for each input. Compile the exact Go
# checker once and keep it in this scan's private scratch directory.
prepare_checker() {
  local previous='' argument
  for argument; do
    if [[ "$previous" == --preprocess && "$argument" == "$root/scripts/portal-links-preprocess.sh" ]]; then
      PORTAL_LINK_TEST_BINARY="$work/portal-links"
      env -u GITHUB_TOKEN bash "$argument" --prepare "$PORTAL_LINK_TEST_BINARY"
      export PORTAL_LINK_TEST_BINARY
      return
    fi
    previous="$argument"
  done
}
case "${1:-}" in
--github-records) shift ;;
*)
  prepare_checker "$@"
  if [[ -x "$tolerant/lychee" ]]; then PATH="$tolerant:$PATH"; fi
  lychee "$@" --exclude "$github_record"
  exit
  ;;
esac
if [[ ! "${GITHUB_TOKEN:-}" =~ ^[a-zA-Z0-9_.-]+$ || "$GITHUB_TOKEN" == HIDDEN_BY_MEGALINTER ]]; then
  echo 'GitHub reference checker requires a read-only credential' >&2
  exit 1
fi

if [[ $# == 0 ]]; then
  cd "$root"
  env -u GITHUB_TOKEN node --input-type=module - "$root" >"$work/arguments" <<'NODE'
import { readFileSync } from 'node:fs';
import { load } from 'js-yaml';

const options = load(readFileSync('.mega-linter.yml', 'utf8')).SPELL_LYCHEE_ARGUMENTS;
for (const option of options) {
  process.stdout.write(option.replace('/github/workspace', process.argv[2]) + '\0');
}
NODE
  git ls-files -z -- '*.md' '*.mdx' '*.markdown' '*.html' '*.htm' '*.rst' '*.txt' \
    '*.json' '*.jsonc' '*.json5' '*.yaml' '*.yml' >"$work/sources"
  [[ -s "$work/sources" ]] || {
    echo 'GitHub reference checker found no source inputs' >&2
    exit 1
  }
  # Resolve root-relative site links during discovery. Only GitHub API records
  # from that discovery are requested below.
  set -- --root-dir "$root"
  while IFS= read -r -d '' input; do set -- "$@" "$input"; done <"$work/arguments"
  while IFS= read -r -d '' input; do set -- "$@" "$input"; done <"$work/sources"
fi
prepare_checker "$@"
# Lychee can warn and skip a failed input while the dump still exits successfully.
if ! env -u GITHUB_TOKEN lychee "$@" --no-progress --dump >"$work/discovered" 2>"$work/discovery-errors" ||
  [[ -s "$work/discovery-errors" ]]; then
  echo 'GitHub reference discovery did not complete cleanly' >&2
  exit 1
fi
sort -u "$work/discovered" >"$work/records"

checked=0
while IFS= read -r record || [[ -n "$record" ]]; do
  # A dump includes ordinary links even when an include filter is supplied.
  [[ "$record" =~ $github_record ]] || continue
  # GitHub's issue endpoint identifies pull requests through the pull_request field.
  # Bash 3.2 keeps escaped slashes in a quoted replacement, so name both parts.
  pull_path=/pulls/ issue_path=/issues/
  request_url="${record/$pull_path/$issue_path}"
  # Use a regular output file so curl can truncate a failed response before retrying.
  # A 404 or 410 still fails immediately.
  status="$(printf 'header = "Authorization: Bearer %s"\n' "$GITHUB_TOKEN" |
    env -u GITHUB_TOKEN curl --disable --config - --proto '=https' --max-redirs 0 \
      --silent --show-error --connect-timeout 5 --max-time 15 \
      --retry 3 --retry-delay 2 --retry-max-time 30 \
      --output "$work/response" --write-out '%{http_code}' -- "$request_url")"
  if [[ "$status" != 200 ]]; then
    printf 'GitHub reference check failed (%s): %s\n' "$status" "$record" >&2
    exit 1
  fi
  if [[ "$request_url" != "$record" ]] &&
    ! env -u GITHUB_TOKEN jq -es --arg issue "$request_url" --arg pull "$record" \
      "length == 1 and (.[0].url == \$issue and .[0].pull_request.url == \$pull)" "$work/response" >/dev/null 2>&1; then
    printf 'GitHub issue record does not confirm the pull request: %s\n' "$record" >&2
    exit 1
  fi
  ((checked += 1))
done <"$work/records"
printf 'Verified %d GitHub API references.\n' "$checked"

#!/usr/bin/env bash
# Find the faults that most often fail the whole-repository scan before they are pushed.
# It looks at everything that differs from main, committed or not. CI keeps its own scans.
# Usage: npm run check:changes [-- <base>], where the base is origin/main unless it is named.
set -euo pipefail
export LC_ALL=C
cd "$(dirname "${BASH_SOURCE[0]}")/.."
tools=node_modules/.bin
for tool in cspell jscpd htmlhint secretlint; do
  [[ -x "$tools/$tool" ]] || {
    echo "check-changes: $tool is missing. Run npm ci first." >&2
    exit 2
  }
done
base="$(git merge-base "${1:-origin/main}" HEAD)"

# Read here, so that a failure of git stops the check.
changed="$(git -c core.quotePath=false diff --name-only --diff-filter=d "$base")"
untracked="$(git -c core.quotePath=false ls-files --others --exclude-standard)"
all=() go=() html=()
while IFS= read -r file; do
  [[ -f "$file" && ! -L "$file" ]] || continue
  all+=("$file")
  case "$file" in
  *.go) go+=("$file") ;;
  web/src/app.html) ;; # .mega-linter.yml leaves it out too: each page brings its own title.
  *.html) html+=("$file") ;;
  esac
done <<<"$changed
$untracked"
((${#all[@]})) || {
  echo 'check-changes: nothing differs from the base.'
  exit 0
}

failed=()
# Run every check, so that one push fixes everything it finds.
check() {
  local name="$1"
  shift
  "$@" || failed+=("$name")
}

spelling=("$tools/cspell" lint --config .cspell.public.json --no-config-search --no-progress --no-summary --no-must-find-files)
# CI also reads the file names, as words.
names() { printf '%s\n' "${all[@]}" | tr '/._-' ' ' | "${spelling[@]}" stdin; }
unformatted() {
  local found
  found="$(gofmt -l "${go[@]}")" || return 1
  [[ -z "$found" ]] || {
    printf 'Run gofmt -w on:\n%s\n' "$found"
    return 1
  }
}
# The files and limits of MegaLinter's own settings, which CI uses.
repeated() {
  local report
  report="$("$tools/jscpd" --reporters console --threshold 0 --ignore \
    '**/node_modules/**,**/dist/**,**/*cache*/**,**/*.json,**/*.yaml,**/*.yml,**/*.md,**/*.html,**/*.xml,**/*.svg' . 2>&1)" && return 0
  # Say where it is, without the table of all file types.
  grep -vF -e '│' -e '─' <<<"$report"
  return 1
}

check spelling "${spelling[@]}" "${all[@]}"
check 'spelling of file names' names
check 'repeated code' repeated
check secrets "$tools/secretlint" "${all[@]}"
((${#go[@]} == 0)) || check 'Go formatting' unformatted
((${#html[@]} == 0)) || check 'HTML rules' "$tools/htmlhint" --config .htmlhintrc "${html[@]}"

if ((${#failed[@]})); then
  echo
  printf 'check-changes: found a fault in: %s\n' "${failed[@]}"
  exit 1
fi
echo "check-changes: ${#all[@]} changed files, no fault found."

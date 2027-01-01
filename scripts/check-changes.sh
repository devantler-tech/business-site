#!/usr/bin/env bash
# cspell:words RSTART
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
# Count only complete pairs from the pinned detector's console report.
duplicate_scope() {
  awk '
    FILENAME == ARGV[1] { changed[$0] = 1; next }
    /^Clone found \(/ {
      if (pairs && in_pair != 2) incomplete = 1
      pairs++
      in_pair = 0
      next
    }
    /^( - |   )/ && match($0, / \[[0-9]+:[0-9]+ - [0-9]+:[0-9]+\]( \([0-9]+ lines, [0-9]+ tokens\))?$/) {
      if (!pairs) incomplete = 1
      file = substr($0, 1, RSTART - 1)
      sub(/^( - |   )/, "", file)
      sub(/^\.\//, "", file)
      in_pair++
      locations++
      if (file in changed) touched++
      next
    }
    /^Found [0-9]+ clones?\.$/ { reported = $2; summaries++ }
    /^ERROR: / {
      if ($0 ~ /^ERROR: jscpd found too many duplicates \(/) thresholds++
      else incomplete = 1
    }
    END {
      if (pairs && !incomplete && in_pair == 2 && summaries == 1 && pairs == reported && thresholds == 1)
        printf "check-changes: %d of %d duplicate locations touch changed files.\n", touched, locations
    }
  ' <(printf '%s\n' "${all[@]}") - <<<"$1"
}

# The files and limits of MegaLinter's own settings, which CI uses.
repeated() {
  local report result=0
  report="$("$tools/jscpd" --reporters console --config .jscpd.json . 2>&1)" || result=$?
  ((result != 0)) || return 0
  # Say where it is, without the table of all file types.
  grep -vF -e '│' -e '─' <<<"$report"
  if ((result == 1)); then duplicate_scope "$report"; fi
  return 1
}

# .editorconfig allows no spaces at the end of a line, and wants every text file to end with a new line.
line_endings() {
  local file text=() found=0 status=0
  for file in "${all[@]}"; do
    # An empty file and a picture have no lines to check.
    grep -qI '' "$file" && text+=("$file")
  done
  ((${#text[@]})) || return 0
  grep -nE '[[:blank:]]+$' /dev/null "${text[@]}" || status=$?
  case "$status" in
  0) found=1 ;;
  1) ;;
  *) return 1 ;;
  esac
  for file in "${text[@]}"; do
    [[ -z "$(tail -c 1 "$file")" ]] || {
      echo "$file has no new line at the end."
      found=1
    }
  done
  return "$found"
}

check spelling "${spelling[@]}" "${all[@]}"
check 'spelling of file names' names
check 'repeated code' repeated
check secrets "$tools/secretlint" "${all[@]}"
check 'line endings' line_endings
((${#go[@]} == 0)) || check 'Go formatting' unformatted
((${#html[@]} == 0)) || check 'HTML rules' node scripts/html-rules.mjs "${html[@]}"

if ((${#failed[@]})); then
  echo
  printf 'check-changes: found a fault in: %s\n' "${failed[@]}"
  exit 1
fi
echo "check-changes: ${#all[@]} changed files, no fault found."

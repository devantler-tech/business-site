#!/usr/bin/env bash
# The quick check finds one fault of every kind it promises, and passes without one.
# cspell:ignore mispeled
set -euo pipefail
root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
work="$(mktemp -d)"
trap 'rm -r -- "$work"' EXIT
block() {
  printf 'package example\n\nfunc %s(values []int) int {\n\ttotal := 0\n' "$1"
  printf '\tfor index, value := range values {\n\t\tif index > 2 && value > 3 {\n\t\t\ttotal += value * index\n\t\t}\n'
  printf '\t\tif value < 0 {\n\t\t\ttotal -= value\n\t\t}\n\t}\n\treturn total + len(values)\n}\n'
}

if [[ "${1:-}" == --duplicates && $# == 2 ]]; then
  detector="$(command -v "$2")"
  cd "$work"
  block sum >first.go
  block total >second.go
  result=0
  log="$("$detector" --reporters console --config "$root/.jscpd.json" . 2>&1)" || result=$?
  if [[ "$result" != 1 || "$log" != *first.go* || "$log" != *second.go* ]]; then
    printf 'FAIL: expected a duplicate between the two fixture files\n%s\n' "$log" >&2
    exit 1
  fi
  printf 'package example\n\nfunc total(values []int) int { return len(values) }\n' >second.go
  "$detector" --reporters console --config "$root/.jscpd.json" .
  echo 'duplicate fixture: PASS'
  exit
fi

git() { command git -C "$work" -c user.name=test -c user.email=test@example.invalid -c commit.gpgsign=false "$@"; }

mkdir "$work/scripts" "$work/pages"
cp "$root"/scripts/{check-changes.sh,html-rules.mjs} "$work/scripts/"
cp "$root"/{.cspell.json,.cspell.public.json,.htmlhintrc,.jscpd.json,.secretlintrc.json} "$work/"
ln -s "$root/node_modules" "$work/node_modules"
echo node_modules >"$work/.gitignore"
block sum >"$work/first.go"
echo '<p>Hello</p>' >"$work/pages/hello.html"
git init -q -b main
git add .
git commit -q -m base
git switch -q -c change

run() { output="$(bash "$work/scripts/check-changes.sh" "${1:-main}" 2>&1)"; }
# expect <name of the check> <file> <fault>: the content comes from standard input.
expect() {
  mkdir -p "$(dirname "$work/$2")"
  cat >"$work/$2"
  if run; then
    echo "FAIL: $3 was not found" >&2
    exit 1
  fi
  grep -qxF "check-changes: found a fault in: $1" <<<"$output" || {
    printf 'FAIL: %s was not named\n%s\n' "$3" "$output" >&2
    exit 1
  }
  [[ "$(grep -c '^check-changes: found' <<<"$output")" == 1 ]] || {
    printf 'FAIL: %s was named more than once\n%s\n' "$3" "$output" >&2
    exit 1
  }
  # The file, or for a name the misspelled word itself.
  grep -qF -e "${2##*/}" -e "${2%%/*}" <<<"$output" || {
    printf 'FAIL: the output does not say where %s is\n%s\n' "$3" "$output" >&2
    exit 1
  }
  git checkout -q -- .
  git clean -q -f -d
}

run
grep -q 'nothing differs' <<<"$output"
expect spelling notes.txt 'a misspelled word' <<<'This is a mispeled word.'
expect 'spelling of file names' mispeled/notes.txt 'a misspelled folder' <<<'A good text.'
expect 'repeated code' second.go 'repeated code' < <(block total)
grep -qxF 'check-changes: 1 of 2 duplicate locations touch changed files.' <<<"$output" || {
  printf 'FAIL: the clone report did not identify the changed location\n%s\n' "$output" >&2
  exit 1
}
printf 'package example\n\nfunc total(values []int) int { return len(values) }\n' >"$work/second.go"
run
grep -q 'changed files, no fault found' <<<"$output"
rm "$work/second.go"

# The full scan still fails when both copies are already in the base.
git switch -q -c duplicates main
block total >"$work/second.go"
git add second.go
git commit -q -m 'existing duplicate'
echo 'A good text.' >"$work/notes.txt"
if run duplicates ||
  ! grep -qxF 'check-changes: found a fault in: repeated code' <<<"$output" ||
  ! grep -qxF 'check-changes: 0 of 2 duplicate locations touch changed files.' <<<"$output" ||
  ! grep -qF first.go <<<"$output" || ! grep -qF second.go <<<"$output"; then
  printf 'FAIL: the already committed duplicate was missed or attributed to the change\n%s\n' "$output" >&2
  exit 1
fi
rm "$work/notes.txt"
git switch -q change

expect 'Go formatting' third.go 'unformatted Go' <<<$'package example\n\nvar  answer   = 42'
expect 'HTML rules' pages/hello.html 'an HTML fault' <<<'<p id="one">Hello</p><p id="one">again</p>'
expect 'line endings' notes.txt 'a space at the end of a line' <<<$'A good text. \nMore of it.'
expect 'line endings' fourth.go 'a tab at the end of a line in Go' <<<$'package example\n\nconst query = `SELECT 1,\t\n 2`'
printf 'A good text.' | expect 'line endings' notes.txt 'a missing new line at the end'
# Joined here, so that this file holds no such address itself.
expect secrets settings.txt 'a password' <<<"postgres:""//someone:example-only@db.example.com/app"

# CI leaves the page frame out, because its title comes from each page.
mkdir -p "$work/web/src"
printf '<!doctype html>\n<html lang="en">\n  <head></head>\n</html>\n' >"$work/web/src/app.html"
run || {
  printf 'FAIL: the page frame was refused\n%s\n' "$output" >&2
  exit 1
}
rm -r "$work/web"

# An empty file and a picture have no lines.
: >"$work/empty.txt"
printf '\211PNG\r\n\032\n\0\0 \n ' >"$work/picture.png"
run || {
  printf 'FAIL: an empty file or a picture was refused\n%s\n' "$output" >&2
  exit 1
}
rm "$work/empty.txt" "$work/picture.png"

# A formatter that breaks is a fault and never a pass.
mkdir "$work/broken"
printf '#!/bin/sh\nexit 3\n' >"$work/broken/gofmt"
chmod +x "$work/broken/gofmt"
printf '\n// Changed.\n' >>"$work/first.go"
if PATH="$work/broken:$PATH" run || ! grep -qxF 'check-changes: found a fault in: Go formatting' <<<"$output"; then
  echo 'FAIL: a broken formatter looked like a pass' >&2
  exit 1
fi
rm -r "$work/broken"
git checkout -q -- .

# A committed fault counts too, and a deleted or good file does not.
echo 'This is a mispeled word.' >"$work/notes.txt"
git add notes.txt
git commit -q -m fault
if run; then
  echo 'FAIL: a committed fault was not found' >&2
  exit 1
fi
echo 'This is a good word.' >"$work/notes.txt"
rm "$work/first.go"
run || {
  printf 'FAIL: a good change was refused\n%s\n' "$output" >&2
  exit 1
}
grep -q '1 changed files, no fault found' <<<"$output"

# Without the tools it says so. It never passes.
rm "$work/node_modules"
if run || [[ "$output" != *'Run npm ci first'* ]]; then
  echo 'FAIL: a missing tool looked like a pass' >&2
  exit 1
fi

# A clone report with only one location still fails and does not give a count.
git checkout -q -- first.go
mkdir -p "$work/node_modules/.bin"
for tool in cspell htmlhint secretlint; do
  ln -s "$root/node_modules/.bin/$tool" "$work/node_modules/.bin/$tool"
done
cat >"$work/node_modules/.bin/jscpd" <<'SCANNER'
#!/bin/sh
printf '%s\n' 'Clone found (go)' ' - first.go [2:1 - 8:1] (6 lines, 60 tokens)' 'Found 1 clones.' \
  'ERROR: jscpd found too many duplicates (1.0%) over threshold (0.0%)'
exit 1
SCANNER
chmod +x "$work/node_modules/.bin/jscpd"
if run ||
  ! grep -qxF 'check-changes: found a fault in: repeated code' <<<"$output" ||
  ! grep -qxF ' - first.go [2:1 - 8:1] (6 lines, 60 tokens)' <<<"$output" ||
  grep -qF 'duplicate locations touch changed files.' <<<"$output"; then
  printf 'FAIL: a partial clone report was accepted, hidden, or counted\n%s\n' "$output" >&2
  exit 1
fi
echo 'check-changes: PASS'

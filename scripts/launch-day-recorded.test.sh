#!/usr/bin/env bash
# A later launch day check may only stand down for a success that the workflow itself recorded.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
work="$(mktemp -d)"
trap 'rm -r -- "$work"' EXIT
mkdir "$work/bin"
# A stand-in for gh: applies the script's own filter to stored comments, never the network.
cat >"$work/bin/gh" <<'STUB'
#!/usr/bin/env bash
[[ -f "$COMMENTS" ]] || exit 1
while [[ "$1" != --jq ]]; do shift; done
jq -r "$2" "$COMMENTS"
STUB
chmod +x "$work/bin/gh"
recorded() { PATH="$work/bin:$PATH" COMMENTS="$work/comments.json" bash scripts/launch-day-recorded.sh 2>/dev/null; }
expect() {
  local got
  printf '%s' "$2" >"$work/comments.json"
  got="$(recorded)"
  [[ "$got" == "$1" ]] || { echo "FAIL: $3: got $got, want $1"; exit 1; }
}
workflow=.github/workflows/launch-day-check.yaml
marker="$(sed -n 's/.*text="\(<!-- launch-day-check: success -->\).*/\1/p' "$workflow")"
[[ -n "$marker" ]] || { echo "FAIL: the workflow records no success marker"; exit 1; }

expect false '[]' "no comments"
expect true "[{\"id\":1,\"user\":{\"login\":\"github-actions[bot]\"},\"body\":\"text $marker text\"}]" "an earlier success"
expect false '[{"id":1,"user":{"login":"github-actions[bot]"},"body":"The launch check failed."}]' "an earlier failure"
expect false "[{\"id\":1,\"user\":{\"login\":\"somebody\"},\"body\":\"$marker\"}]" "a marker from somebody else"
rm -- "$work/comments.json"
if recorded >/dev/null; then echo "FAIL: unreadable comments are taken for an answer"; exit 1; fi

# Every step that checks or sends stands down after a success, and success means the last one ran.
[[ "$(grep -c "if: \${{ steps.earlier.outputs.recorded == 'false' }}" "$workflow")" == 4 ]] || { echo "FAIL: a step would run again after a success"; exit 1; }
grep -Fq "always() && steps.earlier.outputs.recorded != 'true'" "$workflow" || { echo "FAIL: a later run would write again"; exit 1; }
grep -Fq "RESULT: \${{ steps.search.outcome }}" "$workflow" || { echo "FAIL: a skipped check could count as a success"; exit 1; }
echo "PASS: a later launch day check stands down only after a recorded success"

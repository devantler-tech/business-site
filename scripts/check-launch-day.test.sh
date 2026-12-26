#!/usr/bin/env bash
# The launch check passes only when every page names the post. A stand-in for curl reads
# pages from a folder, so nothing here touches the network.
set -euo pipefail
here="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
work="$(mktemp -d)"
trap 'rm -r -- "$work"' EXIT
slug=devantler-tech-is-open-for-customers
mkdir "$work/bin"
cat >"$work/bin/curl" <<'STUB'
#!/usr/bin/env bash
file="$PAGES/$(printf '%s' "${*: -1}" | sed -e 's|^https://site.test||' -e 's|/|_|g')"
[[ -f "$file" ]] || exit 22
cat "$file"
printf '\n%s' "${STATUS:-200}"
STUB
chmod +x "$work/bin/curl"

pages() {
  rm -rf -- "$work/pages"
  mkdir "$work/pages"
  echo "Devantler Tech Is Open for Customers" >"$work/pages/_blog_${slug}_"
  echo "$slug" | tee "$work/pages/_blog_" "$work/pages/_blog_rss.xml" >"$work/pages/_sitemap-0.xml"
  echo "Open for new projects" >"$work/pages/_"
  echo "Åben for nye" >"$work/pages/_da_"
}
check() {
  PATH="$work/bin:$PATH" PAGES="$work/pages" LAUNCH_SITE=https://site.test LAUNCH_TRIES=1 bash "$here/check-launch-day.sh" >/dev/null 2>&1
}

pages
check || {
  echo "FAIL: a complete launch is refused"
  exit 1
}
for page in "$work/pages"/*; do
  pages
  echo "something else" >"$page"
  if check; then
    echo "FAIL: passes although $(basename "$page") lacks the post"
    exit 1
  fi
  rm -- "$page"
  if check; then
    echo "FAIL: passes although $(basename "$page") is missing"
    exit 1
  fi
done
pages
if STATUS=301 check; then
  echo "FAIL: a redirect counts as live"
  exit 1
fi
echo "PASS: the launch check needs every page"

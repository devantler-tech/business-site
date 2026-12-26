#!/usr/bin/env bash
# Read the live site until the launch post and every page that names it are there. Sends nothing.
set -euo pipefail
site="${LAUNCH_SITE:-https://devantler.tech}"
tries="${LAUNCH_TRIES:-20}"
pause="${LAUNCH_PAUSE:-60}"
slug=devantler-tech-is-open-for-customers

# has <path> <text>: the page answers 200 without a redirect and holds the text.
has() {
  local body
  body="$(curl --fail --silent --show-error --max-time 20 --write-out '\n%{http_code}' "$site$1")" || return 1
  [[ "${body##*$'\n'}" == 200 && "$body" == *"$2"* ]]
}

for ((try = 1; try <= tries; try++)); do
  missing=()
  has "/blog/$slug/" "Devantler Tech Is Open for Customers" || missing+=("the post")
  has "/blog/" "$slug" || missing+=("the Journal list")
  has "/blog/rss.xml" "$slug" || missing+=("the feed")
  has "/sitemap-0.xml" "$slug" || missing+=("the sitemap")
  has "/" "Open for new projects" || missing+=("the English home page")
  has "/da/" "Åben for nye projekter" || missing+=("the Danish home page")
  if [[ ${#missing[@]} -eq 0 ]]; then
    echo "The launch post is live on every page that names it."
    exit 0
  fi
  printf 'Try %d of %d, still missing:' "$try" "$tries"
  printf ' %s;' "${missing[@]}"
  printf '\n'
  if ((try < tries)); then sleep "$pause"; fi
done
echo "::error::The launch post is not fully live."
exit 1

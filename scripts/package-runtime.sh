#!/usr/bin/env bash
# Build, never deploy: selected public output + its exact Go runtime and notices.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
mode="${1:---release}"
variant="${2:---default}"
frontend="${3:---svelte}"
[[ "$#" -le 3 && ("$mode" == --release || "$mode" == --development) && ("$variant" == --default || "$variant" == --production-template) && "$frontend" == --svelte ]] || {
  printf '%s\n' 'Use --release or --development, --default or --production-template, then optionally --svelte.' >&2
  exit 1
}
profile=default
output=runtime-dist
if [[ "$variant" == --production-template ]]; then
  profile=production-template
  output=runtime-production-dist
fi
revision="$(git rev-parse HEAD)"
[[ "$revision" =~ ^[0-9a-f]{40}$ ]] || exit 1
if [[ "$mode" == --release && -n "$(git status --porcelain --untracked-files=normal)" ]]; then
  printf '%s\n' 'Release packages require a clean checkout; commit the source or use --development.' >&2
  exit 1
fi
node_minimum="$(cat .node-version)"
node_version_pattern='([1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)'
[[ "$node_minimum" =~ ^${node_version_pattern}$ ]] || {
  printf 'Set .node-version to an exact Node version before packaging.\n' >&2
  exit 1
}
node_minimum_parts=("${BASH_REMATCH[@]}")
[[ "$(node --version)" =~ ^v${node_version_pattern}$ &&
"${BASH_REMATCH[1]}" == "${node_minimum_parts[1]}" ]] &&
  ((BASH_REMATCH[2] > node_minimum_parts[2] || (\
  BASH_REMATCH[2] == node_minimum_parts[2] && BASH_REMATCH[3] >= node_minimum_parts[3]))) &&
  [[ "$(npm --version)" == 11.* ]] || {
  printf 'Use Node %s or newer within major %s and npm 11 before packaging.\n' "$node_minimum" "${node_minimum_parts[1]}" >&2
  exit 1
}
[[ "$(go version)" == "go version go1.27.5 "* ]] || {
  printf '%s\n' 'Use the exact Go 1.27.5 toolchain before packaging.' >&2
  exit 1
}
# A local workspace or Go flag must not replace the versions in server/go.mod.
export GOTOOLCHAIN=local LC_ALL=C GOWORK=off GOFLAGS=-mod=readonly
mkdir -p "$output"
inputs=""
later=""
cleanup_inputs() {
  if [[ -n "$later" ]]; then rm -rf -- "$later"; fi
  if [[ -n "$inputs" ]]; then
    rm -f -- "$inputs/stars.json"
    rmdir -- "$inputs"
  fi
}
trap cleanup_inputs EXIT
build_env=(env -u FEATURE_PREVIEW_BANNER -u FEATURE_OFFER_COPY -u FEATURE_COMPANY_IDENTITY -u COMPANY_POSTAL_ADDRESS -u PUBLIC_STARS_SNAPSHOT -u PUBLIC_CONTENT_PROFILE)
# One fixed time for the whole package, so a scheduled post is either in the ordinary site
# or in a later version, also when its moment passes while this script runs.
site_at="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
build_env+=("PUBLIC_SITE_AT=$site_at")
build_env+=("PUBLIC_CONTENT_PROFILE=$profile" "FEATURE_COMPANY_IDENTITY=false" "COMPANY_POSTAL_ADDRESS=" "FEATURE_PREVIEW_BANNER=false" "FEATURE_OFFER_COPY=false" "FEATURE_PORTAL_PRIVACY=false" "FEATURE_ADDONS=false" "FEATURE_COACHING_CASE_STUDY=false")
build_env+=("FEATURE_PROJECT_PRICE_CLARITY=false" "FEATURE_PROJECT_INQUIRY=false" "FEATURE_VISITOR_STATISTICS=false" "FEATURE_STATISTICS_QUESTION=false")
build_env+=("FEATURE_BOOKKEEPER_CASE_STUDY=false")
build_env+=("FEATURE_WORKSHOP_CASE_STUDY=false")
build_env+=("FEATURE_COMPANY_SPONSORSHIP=false")
build_env+=("FEATURE_AGENT_PLUGINS_SETUP=false")
build_env+=("FEATURE_INTEGRATION_OFFER_PAGE=false")
build_env+=("FEATURE_WEB_APP_OFFER_PAGE=false")
build_env+=("FEATURE_WEBSITE_OFFER_PAGE=false")
build_env+=("FEATURE_HOSTING_OFFER_PAGE=false")
build_env+=("FEATURE_INTEGRATION_EXAMPLE=false")
build_env+=("FEATURE_INDEXNOW=false")
build_env+=("FEATURE_PORTAL_SIGN_UP=false")
if [[ "$profile" == production-template ]]; then
  inputs="$(mktemp -d "$output/public-inputs.XXXXXX")"
  bash scripts/refresh-public-stars.sh "$inputs/stars.json"
  build_env+=("PUBLIC_CONTENT_PROFILE=production-template" "FEATURE_COMPANY_IDENTITY=true" "FEATURE_OFFER_COPY=true" "FEATURE_PORTAL_PRIVACY=true" "FEATURE_COACHING_CASE_STUDY=true" "PUBLIC_STARS_SNAPSHOT=$PWD/$inputs/stars.json")
  build_env+=("FEATURE_INTEGRATION_OFFER_PAGE=true")
  build_env+=("FEATURE_INTEGRATION_EXAMPLE=true")
  build_env+=("FEATURE_WEB_APP_OFFER_PAGE=true")
  build_env+=("FEATURE_WEBSITE_OFFER_PAGE=true")
  build_env+=("FEATURE_INDEXNOW=true")
  build_env+=("FEATURE_PROJECT_PRICE_CLARITY=true")
  build_env+=("FEATURE_PROJECT_INQUIRY=true")
  build_env+=("FEATURE_COMPANY_SPONSORSHIP=true")
  build_env+=("FEATURE_AGENT_PLUGINS_SETUP=true")
  build_env+=("FEATURE_BOOKKEEPER_CASE_STUDY=true")
  build_env+=("FEATURE_WORKSHOP_CASE_STUDY=true")
  build_env+=("FEATURE_VISITOR_STATISTICS=true")
  build_env+=("FEATURE_STATISTICS_QUESTION=true")
fi
public_build_started=$SECONDS
"${build_env[@]}" npm run build
bash scripts/check-portal-artifacts.sh dist
package="$(mktemp -d "$output/package.XXXXXX")"
mkdir -p "$package/public" "$package/notices"
cp -R dist/. "$package/public/"
# One more complete, checked build for every later moment the site changes by itself.
# The server shows that version from then on, without a new release. Only the production
# profile is ever published, so the default one stays as it is now and saves the builds.
moments=""
later_versions=0
if [[ "$profile" == production-template ]]; then
  moments="$(PUBLIC_SITE_AT="$site_at" node scripts/scheduled-site.mjs moments)"
fi
# Most steps of a build use one processor core, so up to four run side by side. Each worker
# writes its own build files. Workers share Git history and both caches of resized pictures, the
# site's own and the framework's for covers. A picture appears there only when it is complete, under a
# name made from its source and settings, so the moment of a build never changes it.
build_later() {
  local number=0 moment copy="$later/copy-$1" picture_cache
  local picture_caches=(node_modules/.cache/content-images web/node_modules/.cache/imagetools)
  mkdir "$copy"
  mkdir -p "${picture_caches[@]}"
  # Each worker creates fresh output. The first build's files are already in the package.
  tar -cf - --exclude=./.git --exclude="./$output" --exclude=./dist --exclude=./web/build \
    "${picture_caches[@]/#/--exclude=./}" . | tar -xf - -C "$copy"
  for picture_cache in "${picture_caches[@]}"; do
    mkdir -p "$copy/$(dirname "$picture_cache")"
    ln -s "$PWD/$picture_cache" "$copy/$picture_cache"
  done
  ln -s "$PWD/.git" "$copy/.git"
  cd "$copy"
  export GIT_OPTIONAL_LOCKS=0
  while IFS= read -r moment; do
    number=$((number + 1))
    [[ $((number % builders)) -eq "$1" ]] || continue
    "${build_env[@]}" "PUBLIC_SITE_AT=$moment" npm run build </dev/null
    bash scripts/check-portal-artifacts.sh dist
    mv dist "$later/$moment"
  done <<<"$moments"
}
if [[ -n "$moments" ]]; then
  later="$(mktemp -d)"
  later_versions="$(grep -c . <<<"$moments")"
  builders="$later_versions"
  [[ "$builders" -le 4 ]] || builders=4
  running=()
  for ((builder = 0; builder < builders; builder++)); do
    build_later "$builder" >"$later/$builder.log" 2>&1 &
    running+=("$!")
  done
  failed=0
  for builder in "${!running[@]}"; do
    wait "${running[$builder]}" || failed=1
    cat "$later/$builder.log"
  done
  [[ "$failed" -eq 0 ]] || {
    printf '%s\n' 'A later version of the site did not build. Its log is above.' >&2
    exit 1
  }
  while IFS= read -r moment; do
    node scripts/scheduled-site.mjs add "$later/$moment" "$package/public" "$moment"
  done <<<"$moments"
fi
if [[ "$profile" == production-template ]]; then
  PUBLIC_SITE_AT="$site_at" node scripts/scheduled-site.mjs check "$package/public"
  if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
    printf 'Built and checked 1 initial version and %d later versions in %d seconds.\n' \
      "$later_versions" "$((SECONDS - public_build_started))" >>"$GITHUB_STEP_SUMMARY" ||
      printf '%s\n' 'Could not write the production build summary.' >&2
  fi
fi
if [[ "$mode" == --release && -n "$(git status --porcelain --untracked-files=normal)" ]]; then
  printf '%s\n' 'The public build changed release source; investigate before packaging.' >&2
  exit 1
fi
# The same build settings as the package below, so the server is compiled only once.
digest="$(cd server && CGO_ENABLED=0 go run -trimpath ./cmd/business-site --check-public --public "../$package/public")"
[[ "$digest" =~ ^[0-9a-f]{64}$ ]] || {
  printf '%s\n' 'Public artifact validation did not return a digest.' >&2
  exit 1
}
(
  cd server
  CGO_ENABLED=0 go build -trimpath -ldflags "-X main.revision=$revision -X main.publicDigest=$digest -X main.buildMode=${mode#--} -X main.publicProfile=$profile" -o "../$package/business-site" ./cmd/business-site
  bash ../scripts/check-runtime-dependencies.sh "../$package/business-site" DEPENDENCIES.md
  # Every actually linked third-party module, not test-only dependencies.
  go list -deps -f '{{if and .Module (not .Module.Main)}}{{.Module.Path}}{{"\t"}}{{.Module.Version}}{{"\t"}}{{.Module.Dir}}{{end}}' ./cmd/business-site | sort -u | while IFS=$'\t' read -r module version directory; do
    [[ -n "$module" ]] || continue
    notice_dir="../$package/notices/${module//\//_}@$version"
    mkdir -p "$notice_dir"
    count=0
    listing="../$package/.notices-inventory"
    find "$directory" -maxdepth 1 -type f \( -iname 'LICENSE*' -o -iname 'LICENCE*' -o -iname 'NOTICE*' -o -iname 'COPYING*' -o -iname 'PATENTS*' \) -print0 >"$listing"
    while IFS= read -r -d '' notice; do
      cp "$notice" "$notice_dir/"
      count=$((count + 1))
    done <"$listing"
    rm -- "$listing"
    [[ "$count" -gt 0 ]] || {
      printf '%s\n' 'A linked module lacks packaged upstream license text; investigate before distribution.' >&2
      exit 1
    }
  done
)
bash scripts/package-go-notices.sh "$package/notices"
cp server/DEPENDENCIES.md "$package/notices/DEPENDENCIES.md"
cp server/README.md "$package/README.md"
cp server/MIGRATIONS.md "$package/MIGRATIONS.md"
"$package/business-site" --version >"$package/build-receipt.json"
# ZIP consumers need not retain executable modes. Preserve the complete package
# inside a tar archive before any artifact service handles it.
tar -czf "$output/business-site-runtime.tar.gz" -C "$output" "${package#"$output"/}"
printf 'RUNTIME_PACKAGE=%s\n' "$package"

#!/usr/bin/env bash
# Keep fictional documents outside all public output and destroy them on exit.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
export LC_ALL=C GOTOOLCHAIN=local
scratch="$(mktemp -d)"
trap 'rm -rf -- "$scratch"' EXIT
(
  cd server
  PORTAL_ACCESSIBILITY_DIR="$scratch" go test -p=1 -tags=portalvisual ./internal/identity \
    -run '^TestPortalAccessibilityPages$' -count=1 -timeout=90s
)
node scripts/check-accessibility.mjs portal "$scratch/portal.json"

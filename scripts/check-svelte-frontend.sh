#!/usr/bin/env bash
set -euo pipefail
repo="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
cd "$repo"
npm run lint:public-spelling
npm --prefix web audit
npm --prefix web test
npm --prefix web run check
bash scripts/build-journal-reference.sh
node web/tests/check-reading-reference.mjs
node web/tests/check-feed-reference.mjs
node web/tests/check-discovery-reference.mjs
node web/tests/check-discovery-capture.mjs
npm --prefix web run build
node scripts/check-customer-scope.mjs web/build
node scripts/customer-scope.test.mjs web/build
node web/tests/check-output.mjs enabled
node web/tests/check-projects-output.mjs enabled
node web/tests/check-journal-output.mjs enabled
node web/tests/check-reading-output.mjs enabled
node web/tests/check-feed-output.mjs enabled
node web/tests/check-discovery-output.mjs enabled
node web/tests/discovery-output-controls.mjs
node web/tests/check-snapshot-builds.mjs
if [[ ${1:-} != --frontend-only ]]; then
  bash scripts/check-svelte-company.sh
fi

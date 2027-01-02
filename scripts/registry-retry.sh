#!/usr/bin/env bash
# Run a command again when it fails, because the image registry can be a moment behind (#2379).
# Only for commands that may safely run twice: an upload, a signature or a check.
#
# registry-retry.sh <command> [argument]...
set -euo pipefail

if (($# == 0)); then
  echo 'usage: registry-retry.sh <command> [argument]...' >&2
  exit 2
fi
for delay in ${REGISTRY_RETRY_DELAYS-2 5 10 20}; do
  if "$@"; then exit 0; fi
  echo "The registry may be a moment behind. Trying again in $delay seconds." >&2
  sleep "$delay"
done
"$@"

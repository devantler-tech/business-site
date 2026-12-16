#!/usr/bin/env bash
# Build the unchanged scanner with the selected Go compiler while keeping the scan directory.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
# Install and, if needed, download the toolchain over HTTP/1.1. Checksum
# lookups over HTTP/2 have repeatedly failed on hosted runners.
download_godebug="${GODEBUG:+$GODEBUG,}http2client=0"
if [[ "$(pwd -P)" == "$root" ]]; then
  # The image defaults to GOTOOLCHAIN=local. Let the server module select its
  # compiler while the scanner retains the original whole-repository scope.
  compiler="$(GODEBUG="$download_godebug" GOTOOLCHAIN=auto go -C "$root/server" env GOVERSION)"
else
  compiler="$(go env GOVERSION)"
fi
if [[ ! "$compiler" =~ ^go[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  printf '%s\n' 'source scanner: no stable module-selected Go compiler' >&2
  exit 1
fi
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
# Versioned installation uses no main module. Carry the selected compiler
# explicitly, then run the real binary so go run cannot collapse its exit code.
GODEBUG="$download_godebug" GOBIN="$work" GOTOOLCHAIN="$compiler" \
  go install github.com/google/osv-scanner/v2/cmd/osv-scanner@v2.3.8
status=0
GOTOOLCHAIN="$compiler" "$work/osv-scanner" "$@" || status=$?
exit "$status"

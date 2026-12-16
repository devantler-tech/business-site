#!/usr/bin/env bash
# Run the Go analyzers in the server module during a whole-site scan.
set -euo pipefail

analyzer="${1:-}"
if [[ "$analyzer" != golangci-lint && "$analyzer" != revive ]]; then
  echo 'lint-server-go: expected golangci-lint or revive' >&2
  exit 2
fi
shift

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
if [[ "$(pwd -P)" == "$root" ]]; then
  cd "$root/server"
  export GOTOOLCHAIN=go1.27.5

  if [[ "$analyzer" == revive && $# -gt 0 ]]; then
    arguments=()
    for argument; do
      case "$argument" in
      server/*) arguments+=("${argument#server/}") ;;
      ./server/*) arguments+=("${argument#./server/}") ;;
      *) arguments+=("$argument") ;;
      esac
    done
    set -- "${arguments[@]}"
  fi
fi

if [[ "$analyzer" == golangci-lint ]]; then
  exec go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.14.0 "$@"
fi
exec revive "$@"

#!/usr/bin/env bash
# Method-aware real-template validation; ordinary documents remain Lychee input.
set -euo pipefail
export LC_ALL=C
export GOTOOLCHAIN="${GOTOOLCHAIN:-local}"
case "$GOTOOLCHAIN" in
local | go1.27.5) ;;
*)
  echo 'portal-links: use the exact declared compiler, without auto selection' >&2
  exit 2
  ;;
esac
[[ $# == 1 || ($# == 2 && $1 == --prepare) ]] || {
  echo 'portal-links: exactly one input or a preparation output is required' >&2
  exit 2
}
source_path="$1"
[[ "$source_path" == /* ]] || source_path="$PWD/$source_path"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
cd "$root/server"
[[ "$(go version)" == 'go version go1.27.5 '* ]] || {
  echo 'portal-links: incorrect compiler version' >&2
  exit 2
}
if [[ $# == 2 ]]; then
  [[ "$2" == /* && ! -e "$2" && ! -L "$2" ]] || {
    echo 'portal-links: preparation requires a new absolute output path' >&2
    exit 2
  }
  exec go test -c -o "$2" ./internal/identity
fi

scratch="$(mktemp -d)"
trap 'rm -rf -- "$scratch"' EXIT
checker="${PORTAL_LINK_TEST_BINARY:-$scratch/check}"
if [[ -z "${PORTAL_LINK_TEST_BINARY:-}" ]]; then
  go test -c -o "$checker" ./internal/identity
fi
[[ "$checker" == /* && -f "$checker" && -x "$checker" && -O "$checker" && ! -L "$checker" ]] || {
  echo 'portal-links: prepared checker is not a local executable owned by this user' >&2
  exit 2
}
if ! "$checker" -test.run '^TestPortalLinkPreprocessor$' -test.timeout 30s \
  -portal-link-source "$source_path" -portal-link-output "$scratch/rendered" >"$scratch/receipt"; then
  cat "$scratch/receipt" >&2
  exit 1
fi
[[ -f "$scratch/rendered" && -s "$scratch/rendered" ]] || {
  echo 'portal-links: no complete output' >&2
  exit 2
}
cat "$scratch/rendered"

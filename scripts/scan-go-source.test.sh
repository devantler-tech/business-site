#!/usr/bin/env bash
# Preserve the real source scanner, target arguments and its failure status.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd -P)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
yq -o=json '.' "$root/.mega-linter.yml" >"$tmp/config.json"
jq -e '.REPOSITORY_OSV_SCANNER_CLI_EXECUTABLE == ["bash", "/github/workspace/scripts/scan-go-source.sh"] and
  .REPOSITORY_OSV_SCANNER_DISABLE_ERRORS != true and
  ((.DISABLE_LINTERS // []) | index("REPOSITORY_OSV_SCANNER") | not)' "$tmp/config.json" >/dev/null || {
  echo 'FAIL: OSV must retain complete analysis through the module-selected compiler' >&2
  exit 1
}
mkdir "$tmp/bin" "$tmp/module"
cat >"$tmp/bin/go" <<'GO'
#!/usr/bin/env bash
set -eu
if [ "$SCAN_CWD" = "$SCAN_ROOT" ] && [ "${1:-}" = -C ]; then
  [ "$#" -eq 4 ] && [ "$2" = "$SCAN_ROOT/server" ] || exit 40
  [ "${GOTOOLCHAIN:-}" = auto ] || exit 41
  [ "${GODEBUG:-}" = 'http2client=1,netdns=go,http2client=0' ] || exit 42
  shift 2
elif [ "${1:-}" = env ]; then
  [ "$SCAN_CWD" != "$SCAN_ROOT" ] || exit 43
  [ "${GODEBUG:-}" = 'http2client=1,netdns=go' ] || exit 35
fi
if [ "$#" -eq 2 ] && [ "$1" = env ] && [ "$2" = GOVERSION ]; then
  if [ "$SCAN_CASE" = compiler-failure ]; then exit 19; fi
  case "$SCAN_CASE" in
    compiler-empty) printf '\n' ;;
    compiler-invalid) printf 'go1.27.5 invalid\n' ;;
    *) printf 'go1.27.5\n' ;;
  esac
  exit 0
fi
[ "$PWD" = "$SCAN_CWD" ] || exit 31
[ "${GOTOOLCHAIN:-}" = go1.27.5 ] || exit 32
[ "$#" -eq 2 ] && [ "$1" = install ] && [ "$2" = github.com/google/osv-scanner/v2/cmd/osv-scanner@v2.3.8 ] || exit 33
[ "${GODEBUG:-}" = 'http2client=1,netdns=go,http2client=0' ] || { echo 'installation did not select HTTP/1.1' >&2; exit 36; }
[ "${GOSUMDB:-}" = sum.golang.org ] || exit 37
if [ "$SCAN_CASE" = compiler-build-failure ]; then exit 17; fi
cat > "$GOBIN/osv-scanner" <<'SCANNER'
#!/usr/bin/env bash
set -eu
[ "$PWD" = "$SCAN_CWD" ] || exit 34
[ "${GOTOOLCHAIN:-}" = go1.27.5 ] || exit 44
[ "${GODEBUG:-}" = 'http2client=1,netdns=go' ] || exit 38
[ "${GOSUMDB:-}" = sum.golang.org ] || exit 39
printf '%s\n' "$@" > "$SCAN_ARGS"
if [ "$SCAN_CASE" = scan-failure ]; then exit 23; fi
SCANNER
chmod +x "$GOBIN/osv-scanner"
GO
chmod +x "$tmp/bin/go"
printf '%s\n' scan source --recursive . --experimental-exclude 'space directory' >"$tmp/expected"
for target in "$root" "$tmp/module"; do
  for scenario in valid compiler-failure compiler-empty compiler-invalid compiler-build-failure scan-failure; do
    rm -f "$tmp/args"
    set +e
    (cd "$target" && SCAN_CASE="$scenario" SCAN_CWD="$target" SCAN_ROOT="$root" SCAN_ARGS="$tmp/args" PATH="$tmp/bin:$PATH" \
      GODEBUG=http2client=1,netdns=go GOSUMDB=sum.golang.org GOTOOLCHAIN=local \
      bash "$root/scripts/scan-go-source.sh" scan source --recursive . --experimental-exclude 'space directory') >"$tmp/out" 2>"$tmp/err"
    status=$?
    set -e
    case "$scenario" in
    valid)
      if [ "$status" -ne 0 ]; then
        cat "$tmp/err" >&2
        exit "$status"
      fi
      cmp "$tmp/expected" "$tmp/args"
      ;;
    scan-failure)
      [ "$status" -eq 23 ]
      cmp "$tmp/expected" "$tmp/args"
      ;;
    compiler-build-failure)
      [ "$status" -eq 17 ]
      [ ! -e "$tmp/args" ]
      ;;
    *)
      [ "$status" -ne 0 ]
      [ ! -e "$tmp/args" ]
      ;;
    esac
  done
done
printf '%s\n' 'PASS: repository and module targets each preserve the exact arguments and pass six compiler/scanner controls'

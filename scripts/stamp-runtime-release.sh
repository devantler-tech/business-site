#!/usr/bin/env bash
# Add the admitted release to the local deployment that will be signed.
set -euo pipefail
export LC_ALL=C
readonly manifest=deploy/base/webapp.yaml
fail() {
  printf 'runtime release stamp: refused %s\n' "$1" >&2
  exit 1
}
[[ "${VERSION:-}" =~ ^(0|[1-9][0-9]{0,14})\.(0|[1-9][0-9]{0,14})\.(0|[1-9][0-9]{0,14})$ && "${GITHUB_REF:-}" == "refs/tags/v$VERSION" ]] || fail 'version context'
[[ -f "$manifest" && ! -L "$manifest" ]] || fail 'deployment manifest'
yq -o=json -I=0 '.' "$manifest" | jq -e '
  .kind=="WebApp" and (.spec.args | type=="array" and all(.[];
    type=="string" and (test("^-+release-version(=|$)")|not)))
' >/dev/null || fail 'deployment arguments'
VERSION="$VERSION" yq -i '.spec.args += ["--release-version", strenv(VERSION)]' "$manifest"

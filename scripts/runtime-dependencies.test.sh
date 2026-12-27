#!/usr/bin/env bash
# Real executable positive control and independent inventory/failed-read refusals.
set -euo pipefail
export LC_ALL=C GOTOOLCHAIN=local
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
scratch="$(mktemp -d)"
trap 'rm -rf -- "$scratch"' EXIT
# Built with the settings of the real package.
(cd "$root/server" && CGO_ENABLED=0 go build -trimpath -o "$scratch/business-site" ./cmd/business-site)
checker="$root/scripts/check-runtime-dependencies.sh"
inventory="$root/server/DEPENDENCIES.md"
bash "$checker" "$scratch/business-site" "$inventory"
# Local overrides cannot select other versions than server/go.mod.
GOWORK="$scratch/absent.work" GOFLAGS="-modfile=$scratch/absent.mod" bash "$checker" "$scratch/business-site" "$inventory"
reject() {
  local expected="$1"
  shift
  local status=0
  "$@" >"$scratch/result" 2>&1 || status=$?
  [[ "$status" -eq "$expected" ]] || {
    echo "Expected rejection $expected, got $status." >&2
    cat "$scratch/result" >&2
    exit 1
  }
  if grep -q 'inventory verified' "$scratch/result"; then
    echo 'Failed evidence emitted a clean verdict.' >&2
    exit 1
  fi
}
sed '/^| golang.org\/x\/net /d' "$inventory" >"$scratch/missing.md"
reject 1 bash "$checker" "$scratch/business-site" "$scratch/missing.md"
unreviewed="$(printf '%064d' 0)"
# Derive the stale row from the inventory itself, so an updated license cannot turn this into a no-op.
sed -E "/^[|] golang[.]org[/]x[/]net /s/[0-9a-f]{64}/$unreviewed/" "$inventory" >"$scratch/stale.md"
if cmp -s "$inventory" "$scratch/stale.md"; then
  echo 'The stale fixture did not change the inventory.' >&2
  exit 1
fi
reject 1 bash "$checker" "$scratch/business-site" "$scratch/stale.md"
cp "$inventory" "$scratch/extra.md"
printf '| go.uber.org/mock | test-only module | %s |\n' "$unreviewed" >>"$scratch/extra.md"
reject 1 bash "$checker" "$scratch/business-site" "$scratch/extra.md"
cp "$inventory" "$scratch/duplicate.md"
sed -n '/^| golang.org\/x\/net /p' "$inventory" >>"$scratch/duplicate.md"
reject 1 bash "$checker" "$scratch/business-site" "$scratch/duplicate.md"
printf '| broken row |\n' >"$scratch/malformed.md"
reject 1 bash "$checker" "$scratch/business-site" "$scratch/malformed.md"
reject 1 bash "$checker" "$scratch/business-site" "$scratch/absent.md"
reject 2 bash "$checker" "$scratch/missing-binary" "$inventory"
go version -m "$scratch/business-site" >"$scratch/metadata"
mkdir "$scratch/bin"
printf '#!/usr/bin/env bash\ncat "%s"\nexit "%s"\n' "\$DEPENDENCY_TEST_METADATA" "\${DEPENDENCY_TEST_STATUS:-0}" >"$scratch/bin/go"
chmod 755 "$scratch/bin/go"
# Complete matching output followed by failure must not become a clean verdict.
reject 2 env PATH="$scratch/bin:$PATH" DEPENDENCY_TEST_METADATA="$scratch/metadata" DEPENDENCY_TEST_STATUS=42 bash "$checker" "$scratch/business-site" "$inventory"
sed '/golang.org\/x\/net/,$d' "$scratch/metadata" >"$scratch/partial"
reject 2 env PATH="$scratch/bin:$PATH" DEPENDENCY_TEST_METADATA="$scratch/partial" DEPENDENCY_TEST_STATUS=42 bash "$checker" "$scratch/business-site" "$inventory"
: >"$scratch/empty"
reject 2 env PATH="$scratch/bin:$PATH" DEPENDENCY_TEST_METADATA="$scratch/empty" bash "$checker" "$scratch/business-site" "$inventory"
sed 's@server/cmd/business-site@server/cmd/other@' "$scratch/metadata" >"$scratch/other"
reject 2 env PATH="$scratch/bin:$PATH" DEPENDENCY_TEST_METADATA="$scratch/other" bash "$checker" "$scratch/business-site" "$inventory"
cp "$scratch/metadata" "$scratch/replacement"
printf '\t=>\t./local-module\t(devel)\n' >>"$scratch/replacement"
reject 2 env PATH="$scratch/bin:$PATH" DEPENDENCY_TEST_METADATA="$scratch/replacement" bash "$checker" "$scratch/business-site" "$inventory"
# Move golang.org/x/net to a version that does not exist yet, with a copy of its source to change.
awk '$1 == "dep" { print $2 }' "$scratch/metadata" | (cd "$root/server" &&
  xargs go list -m -f '{{.Path}}{{"\t"}}{{.Version}}{{"\t"}}{{.Dir}}') >"$scratch/modules"
source="$(awk -F '\t' '$1 == "golang.org/x/net" { print $3 }' "$scratch/modules")"
mkdir "$scratch/net"
find "$source" -maxdepth 1 -type f -exec cp {} "$scratch/net/" \;
chmod -R u+w "$scratch/net"
awk '$1 == "dep" && $2 == "golang.org/x/net" { sub($3, "v9.9.9") } { print }' "$scratch/metadata" >"$scratch/bumped-metadata"
awk -F '\t' -v OFS='\t' -v directory="$scratch/net" '$1 == "golang.org/x/net" { $2 = "v9.9.9"; $3 = directory } { print }' "$scratch/modules" >"$scratch/bumped-modules"
cat >"$scratch/bin/go" <<'FAKE'
#!/usr/bin/env bash
if [[ "$1" == version ]]; then cat "$DEPENDENCY_TEST_METADATA"; else cat "$DEPENDENCY_TEST_MODULES"; fi
FAKE
bumped() { env PATH="$scratch/bin:$PATH" DEPENDENCY_TEST_METADATA="$scratch/bumped-metadata" DEPENDENCY_TEST_MODULES="$scratch/$1" bash "$checker" "$scratch/business-site" "$inventory"; }
# A version-only update needs no inventory edit.
bumped bumped-modules
# The executable and server/go.mod must agree on every version.
reject 2 bumped modules
# The source of every module must be present.
sed "s@$scratch/net@@" "$scratch/bumped-modules" >"$scratch/unlocated-modules"
reject 2 bumped unlocated-modules
printf 'An added condition.\n' >>"$scratch/net/LICENSE"
reject 1 bumped bumped-modules
cp "$source/LICENSE" "$scratch/net/LICENSE"
bumped bumped-modules
printf 'A new notice.\n' >"$scratch/net/NOTICE"
reject 1 bumped bumped-modules
rm -- "$scratch/net/NOTICE" "$scratch/net/PATENTS" "$scratch/net/LICENSE"
reject 1 bumped bumped-modules
echo 'Runtime license drift, inventory drift and incomplete-metadata refusals passed.'

#!/usr/bin/env bash
# Compare the reviewed license inventory with the modules in the actual packaged executable.
# A new module version passes while its license files are unchanged.
set -euo pipefail
# A local workspace or Go flag must not replace the versions in server/go.mod.
export LC_ALL=C GOTOOLCHAIN=local GOWORK=off GOFLAGS=-mod=readonly
[[ "$#" -eq 2 ]] || {
  echo 'Supply the compiled business-site binary and dependency inventory.' >&2
  exit 2
}
scratch="$(mktemp -d)"
trap 'rm -rf -- "$scratch"' EXIT
if ! go version -m "$1" >"$scratch/build-info" 2>"$scratch/error"; then
  echo 'Runtime dependency metadata could not be read; rebuild with the declared Go compiler.' >&2
  exit 2
fi
awk '
  $1 == "path" { if ($2 != "github.com/devantler-tech/business-site/server/cmd/business-site") bad=1; path++ }
  $1 == "mod" { if ($2 != "github.com/devantler-tech/business-site/server") bad=1; module++ }
  $1 == "=>" { bad=1 }
  $1 == "dep" {
    if (NF != 4 || $2 !~ /^[a-zA-Z0-9.-]+\// || $3 !~ /^v[0-9]/ || seen[$2]++) bad=1
    print $2 "\t" $3; count++
  }
  END { if (bad || path != 1 || module != 1 || count == 0) exit 1 }
' "$scratch/build-info" >"$scratch/compiled" || {
  echo 'Runtime dependency metadata is incomplete or unsupported.' >&2
  exit 2
}
awk -F '|' '
  function trim(value) { gsub(/^[[:space:]]+|[[:space:]]+$/, "", value); return value }
  /^\|/ {
    name=trim($2); license=trim($3); checksum=trim($4)
    if (name == "Compiled module" || name ~ /^-+$/) next
    if (NF != 5 || name !~ /^[a-zA-Z0-9.-]+\// || license == "" || length(checksum) != 64 || checksum ~ /[^0-9a-f]/ || seen[name]++) bad=1
    print name " " checksum; count++
  }
  END { if (bad || count == 0) exit 1 }
' "$2" >"$scratch/authored" || {
  echo 'Dependency inventory is unreadable or malformed; correct its module table.' >&2
  exit 1
}
# The executable names each module and version; the module cache holds the source it was built from.
modules=()
while IFS=$'\t' read -r module _; do modules+=("$module"); done <"$scratch/compiled"
if ! (cd "$(dirname "${BASH_SOURCE[0]}")/../server" &&
  go list -m -f '{{.Path}}{{"\t"}}{{.Version}}{{"\t"}}{{.Dir}}' "${modules[@]}") >"$scratch/sources" 2>"$scratch/error"; then
  echo 'The source of the compiled modules could not be located.' >&2
  exit 2
fi
sort "$scratch/compiled" >"$scratch/compiled-sorted"
cut -f 1,2 "$scratch/sources" | sort >"$scratch/sources-sorted"
if ! diff -u "$scratch/compiled-sorted" "$scratch/sources-sorted"; then
  echo 'The executable was not built from the module versions in server/go.mod; rebuild it.' >&2
  exit 2
fi
: >"$scratch/licenses"
while IFS=$'\t' read -r module _ directory; do
  [[ -n "$directory" && -d "$directory" ]] || {
    printf 'The source of %s is not in the module cache.\n' "$module" >&2
    exit 2
  }
  # The same files that package-runtime.sh distributes as notices.
  (cd "$directory" && find . -maxdepth 1 -type f \( -iname 'LICENSE*' -o -iname 'LICENCE*' -o -iname 'NOTICE*' -o -iname 'COPYING*' -o -iname 'PATENTS*' \) -print0 | sort -z) >"$scratch/files"
  [[ -s "$scratch/files" ]] || {
    printf '%s has no license text; investigate before distribution.\n' "$module" >&2
    exit 1
  }
  checksum="$(cd "$directory" && xargs -0 shasum -a 256 <"$scratch/files" | shasum -a 256)"
  printf '%s %s\n' "$module" "${checksum%% *}" >>"$scratch/licenses"
done <"$scratch/sources"
sort "$scratch/licenses" >"$scratch/licenses-sorted"
sort "$scratch/authored" >"$scratch/authored-sorted"
if ! diff -u "$scratch/authored-sorted" "$scratch/licenses-sorted"; then
  echo 'A compiled module was added or removed, or its license files changed. Review the license, then update server/DEPENDENCIES.md.' >&2
  exit 1
fi
printf 'Compiled runtime dependency inventory verified (%s modules).\n' "$(wc -l <"$scratch/licenses-sorted" | tr -d ' ')"

#!/usr/bin/env bash
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
package=@cspell/dict-da-dk
entry="node_modules/$package"
destination="$root/$entry"
parent="$(dirname "$destination")"
mkdir -p "$parent"
scratch="$(mktemp -d "$parent/.dictionary.XXXXXX")"
trap 'rm -rf "$scratch"' EXIT

# Install only the data package that the site already pins in its npm lockfile.
version="$(jq -er --arg package "$package" '
  .devDependencies[$package] | strings | select(test("^[0-9]+\\.[0-9]+\\.[0-9]+$"))
' "$root/package.json")"
jq -ce --arg package "$package" --arg entry "$entry" --arg version "$version" '
  .packages[$entry] as $locked
  | if $locked.version != $version or
       $locked.resolved != ("https://registry.npmjs.org/" + $package + "/-/dict-da-dk-" + $version + ".tgz") or
       (($locked.integrity // "") | test("^sha512-[A-Za-z0-9+/]+={0,2}$") | not) or
       ($locked | has("dependencies") or has("optionalDependencies") or has("peerDependencies"))
    then error("The spelling dictionary must be locked to the expected npm package with integrity")
    else {
      lockfileVersion: 3,
      packages: {"": {devDependencies: {($package): $version}}, ($entry): $locked}
    }
    end
' "$root/package-lock.json" >"$scratch/package-lock.json"
jq -c '.packages[""] + {private: true}' "$scratch/package-lock.json" >"$scratch/package.json"
(
  cd "$scratch"
  npm ci --ignore-scripts --no-audit --no-fund
)

if [[ -e "$destination" || -L "$destination" ]]; then
  for file in cspell-ext.json da_DK.trie; do
    cmp -s "$scratch/$entry/$file" "$destination/$file" || {
      printf 'The installed spelling dictionary differs from the lockfile. Run npm ci in the site workspace.\n' >&2
      exit 1
    }
  done
else
  mv "$scratch/$entry" "$destination"
fi

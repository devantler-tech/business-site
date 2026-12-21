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
GO111MODULE=off GOTOOLCHAIN=local go run "$root/scripts/megalinter-dictionary-lock.go" "$root" "$scratch"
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

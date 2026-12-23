#!/usr/bin/env bash
# Verify the curated Projects inventory against immutable local Git sources.
set -euo pipefail
export LC_ALL=C GIT_NO_REPLACE_OBJECTS=1 GIT_NO_LAZY_FETCH=1

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)"
portfolio="${GITHUB_WORKSPACE:-$(cd "$script_dir/.." && pwd -P)}"
site="${SITE_ROOT:-$portfolio}"
inventory="$site/src/data/projects-inventory.txt"
catalogue="$site/src/data/public-products.json"
gitmodules="$portfolio/.gitmodules"
automation_path="infrastructure/github/devantler-tech/.github-public"

die() {
  printf '::error::%s\n' "$1" >&2
  exit 1
}

[ -f "$inventory" ] || die "Projects inventory not found"
[ -f "$catalogue" ] || die "Public product catalogue not found"
[ -f "$gitmodules" ] || die ".gitmodules not found"
[ -d "$site/src/content" ] && [ -d "$site/web/src" ] || die "Public site source is incomplete"
automation="$(cd "$portfolio/$automation_path" && pwd -P)" || die "Shared automation checkout not found"

read_gitlink="$(git -C "$portfolio" ls-tree HEAD -- "$automation_path")" || die "Cannot inspect committed automation gitlink"
read -r mode type revision path <<<"$read_gitlink"
if [[ "$mode" != 160000 || "$type" != commit || ! "$revision" =~ ^[0-9a-f]{40}$ || "$path" != "$automation_path" ]]; then
  die "Cannot resolve the committed shared automation gitlink"
fi
checkout="$(git -C "$automation" rev-parse --show-toplevel)" || die "Shared automation checkout is not a Git repository"
[[ "$checkout" == "$automation" ]] || die "Shared automation checkout is not a separate Git repository"
tree="$(git -C "$automation" ls-tree -r "$revision" -- actions .github/workflows)" ||
  die "Pinned shared automation tree is unavailable locally"

entries="$(awk '
  /^[[:space:]]*#/ || NF == 0 { next }
  {
    valid = (($1 == "action" || $1 == "workflow") && NF == 2 && $2 ~ /^[a-z0-9_-]+$/) ||
            ($1 == "product" && NF == 2 && $2 ~ /^[a-z0-9._-]+$/) ||
            ($1 == "submodule" && NF == 3 && $2 ~ /^[a-z0-9._\/-]+$/ && $3 ~ /^(section|grouped|infra|omitted)$/)
    if (!valid || seen[$1, $2]++) {
      invalid = 1
      next
    }
    counts[$1]++
    print $1, $2
  }
  END {
    if (invalid || !counts["action"] || !counts["workflow"] || !counts["product"] || !counts["submodule"]) exit 1
  }
' "$inventory")" || die "Invalid Projects inventory: every category needs well-formed unique entries"

actions="$(awk -F '\t' '$1 ~ /^100(644|755) blob / && $2 ~ /^actions\/[^\/]+\/action\.ya?ml$/ {
  split($2, path, "/"); print path[2]
}' <<<"$tree" | sort -u)"
workflow_paths="$(awk -F '\t' '$1 ~ /^100(644|755) blob / && $2 ~ /^\.github\/workflows\/[^\/]+\.ya?ml$/ { print $2 }' <<<"$tree")"
workflows="$(
  node --input-type=module - "$automation" "$revision" "$script_dir/../package.json" "$workflow_paths" <<'NODE'
import { execFileSync } from 'node:child_process';
import { createRequire } from 'node:module';
import { parse, resolve } from 'node:path';

const [checkout, revision, packagePath, paths] = process.argv.slice(2);
const { load } = createRequire(resolve(packagePath))('js-yaml');
const names = new Set();
for (const path of paths.split('\n').filter(Boolean)) {
  let reusable;
  try {
    const source = execFileSync('git', ['--no-replace-objects', '-C', checkout, 'show', `${revision}:${path}`], { encoding: 'utf8' });
    const events = load(source)?.on;
    if (typeof events === 'string') reusable = events === 'workflow_call';
    else if (Array.isArray(events) && events.every(event => typeof event === 'string')) {
      reusable = events.includes('workflow_call');
    } else if (events && typeof events === 'object' && !Array.isArray(events)) {
      reusable = Object.hasOwn(events, 'workflow_call');
    } else throw new Error('on must be an event name, sequence or mapping');
  } catch {
    console.error(`::error file=${path}::Cannot parse workflow triggers in the pinned automation tree`);
    process.exit(1);
  }
  if (reusable) {
    const name = parse(path).name;
    if (names.has(name)) {
      console.error(`::error file=${path}::Duplicate reusable workflow basename: ${name}`);
      process.exit(1);
    }
    names.add(name);
  }
}
process.stdout.write([...names].sort().join('\n'));
NODE
)" || die "Cannot read reusable workflows from the pinned automation tree"

submodules="$(git config --no-includes --null --file "$gitmodules" --get-regexp '^submodule\..*\.path$' |
  tr '\000' '\n' | awk 'NR % 2 == 0 { print } END { if (NR % 2 != 0) exit 1 }' | sort -u)" ||
  die "Cannot read submodule paths in .gitmodules"
products="$(jq -er '
  if type == "array" and length > 0 and
    all(.[]; type == "object" and (.repository | type == "string" and test("^[a-z0-9._-]+$"))) and
    ([.[].repository] | length == (unique | length))
  then .[].repository else error("Expected unique public product repository slugs") end
' "$catalogue" | sort)" || die "Cannot read the public product catalogue"

failed=0
compare() {
  local key="$1" label="$2" actual="$3" expected missing stale
  expected="$(awk -v key="$key" '$1 == key { print $2 }' <<<"$entries" | sort)"
  if [[ "$expected" == "$actual" ]]; then
    printf 'OK: %s inventory matches its source.\n' "$label"
  else
    missing="$(comm -23 <(printf '%s\n' "$actual" | sed '/^$/d') <(printf '%s\n' "$expected") | paste -sd, -)"
    stale="$(comm -13 <(printf '%s\n' "$actual" | sed '/^$/d') <(printf '%s\n' "$expected") | paste -sd, -)"
    printf '::error file=src/data/projects-inventory.txt::%s drift. Missing from inventory: [%s]. Stale in inventory: [%s].\n' "$label" "${missing:-none}" "${stale:-none}" >&2
    failed=1
  fi
}

compare action 'Composite Actions' "$actions"
compare workflow 'Reusable Workflows' "$workflows"
compare submodule 'Submodule representation' "$submodules"
compare product 'Public product catalogue' "$products"

# Source links and generated product URLs also get checked before a site build.
for name in reusable-workflows actions maintenance; do
  pattern="https://github[.]com/devantler-tech/$name([.]git)?([^[:alnum:]_.-]|$)"
  if hits="$(grep -rEliI -- "$pattern" "$site/src" "$site/web/src")"; then
    while IFS= read -r hit; do
      printf '::error file=%s::Retired-repo link to %s. Use devantler-tech/.github.\n' "${hit#"$site"/}" "$name" >&2
    done <<<"$hits"
    failed=1
  elif [ "$?" -ne 1 ]; then
    die "Cannot inspect public source for retired-repo links"
  fi
  if grep -Fxq -- "$name" <<<"$products"; then
    printf '::error::Retired-repo link: the public catalogue generates a link to %s. Use devantler-tech/.github.\n' "$name" >&2
    failed=1
  fi
done

exit "$failed"

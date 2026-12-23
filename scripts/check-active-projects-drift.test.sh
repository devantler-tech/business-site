#!/usr/bin/env bash
# Test the real checker on an offline portfolio with committed automation pins.
set -euo pipefail

checker="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)/check-active-projects-drift.sh"
scratch="$(mktemp -d)"
trap 'rm -rf -- "$scratch"' EXIT
base="$scratch/base"
nested="$scratch/nested-source"
automation_path="infrastructure/github/devantler-tech/.github-public"
inventory_path="src/data/projects-inventory.txt"

commit() {
  git -C "$1" -c user.name=Fixture -c user.email=fixture@example.invalid -c commit.gpgsign=false commit -qm fixture
}

record_pin() {
  git -C "$root" update-index --add --cacheinfo "160000,$1,$automation_path"
  commit "$root"
}

stage_automation() {
  git -C "$automation" add -- actions .github/workflows
  git -C "$automation" update-index --add --cacheinfo "160000,$nested_pin,actions/nested"
  commit "$automation"
}

publish_automation() {
  stage_automation
  record_pin "$(git -C "$automation" rev-parse HEAD)"
}

select_fixture() {
  root="$1"
  site="$root/site"
  automation="$root/$automation_path"
  inventory="$site/$inventory_path"
}

fresh() {
  local destination
  destination="$(mktemp -d "$scratch/case.XXXXXXXX")"
  cp -R "$base/." "$destination/"
  select_fixture "$destination"
}

run_check() {
  GITHUB_WORKSPACE="$root" SITE_ROOT="$site" bash "$checker"
}

pass_case() {
  local label="$1"
  if ! run_check >"$root/result" 2>&1; then
    cat "$root/result" >&2
    printf 'Failed positive control: %s\n' "$label" >&2
    exit 1
  fi
  printf 'PASS: %s\n' "$label"
}

fail_case() {
  local label="$1" expected="$2"
  if run_check >"$root/result" 2>&1 || ! grep -Fq -- "$expected" "$root/result"; then
    cat "$root/result" >&2
    printf 'Failed negative control: %s (expected %s)\n' "$label" "$expected" >&2
    exit 1
  fi
  printf 'PASS: %s\n' "$label"
}

git init -q "$nested"
printf '%s\n' 'name: Nested fixture' >"$nested/action.yml"
git -C "$nested" add -- action.yml
commit "$nested"
nested_pin="$(git -C "$nested" rev-parse HEAD)"

select_fixture "$base"
mkdir -p "$automation/actions/"{alpha,beta,current-alpha} "$automation/.github/workflows" \
  "$site/src/"{content,data} "$site/web/src"
git init -q "$root"
git init -q "$automation"
cat >"$root/.gitmodules" <<'GITMODULES'
[submodule "apps/demo"]
    path = apps/demo
    url = https://example.invalid/demo
[submodule "templates/demo"]
    path = templates/demo
    url = https://example.invalid/template
[submodule "automation"]
    path = infrastructure/github/devantler-tech/.github-public
    url = https://example.invalid/automation
GITMODULES
git -C "$root" add -- .gitmodules
for action in alpha beta current-alpha; do
  printf '%s\n' 'name: Fixture' >"$automation/actions/$action/action.yaml"
done
printf 'on:\n  workflow_call:\n' >"$automation/.github/workflows/ci-one.yaml"
printf 'on: workflow_call\n' >"$automation/.github/workflows/cd-two.yml"
printf 'on: [push, workflow_call]\n' >"$automation/.github/workflows/current-ci.yml"
printf 'on: push\n' >"$automation/.github/workflows/ordinary.yaml"
cat >"$inventory" <<'INVENTORY'
action alpha
action beta
action current-alpha
workflow ci-one
workflow cd-two
workflow current-ci
submodule apps/demo grouped
submodule templates/demo omitted
submodule infrastructure/github/devantler-tech/.github-public section
product .github
product ksail
INVENTORY
printf '[{"repository":".github"},{"repository":"ksail"}]\n' >"$site/src/data/public-products.json"
printf '%s\n' 'https://github.com/devantler-tech/.github' >"$site/web/src/links.txt"
publish_automation

pass_case 'pinned catalogue and separately checked out site'
fresh
pass_case 'nested Git link without its checkout'
cp "$root/result" "$root/without-nested"
git clone -q --no-hardlinks -- "$nested" "$automation/actions/nested"
pass_case 'initialized nested action leaves the pinned catalogue unchanged'
cmp "$root/without-nested" "$root/result"

fresh
mkdir -p "$automation/actions/dirty"
printf '%s\n' 'name: Dirty action' >"$automation/actions/dirty/action.yml"
printf 'on: workflow_call\n' >"$automation/.github/workflows/dirty.yml"
pass_case 'untracked checkout additions are ignored'
stage_automation
pass_case 'a different checked-out automation commit cannot replace the gitlink pin'
record_pin "$(git -C "$automation" rev-parse HEAD)"
fail_case 'changed gitlink exposes real additions' 'Composite Actions drift'
grep -Fq 'Reusable Workflows drift' "$root/result"

fresh
mv "$automation/actions/beta" "$automation/actions/renamed"
publish_automation
fail_case 'same-count action rename is detected' 'Missing from inventory: [renamed]. Stale in inventory: [beta]'

fresh
git -C "$automation" rm -q actions/alpha/action.yaml
publish_automation
fail_case 'removed action is detected' 'Stale in inventory: [alpha]'

fresh
mv "$automation/actions/beta/action.yaml" "$automation/actions/beta/action.yml"
publish_automation
pass_case 'both action manifest extensions are recognized'

fresh
mv "$automation/.github/workflows/cd-two.yml" "$automation/.github/workflows/other.yml"
publish_automation
fail_case 'same-count callable workflow rename is detected' 'Missing from inventory: [other]. Stale in inventory: [cd-two]'

fresh
git -C "$automation" rm -q .github/workflows/cd-two.yml
publish_automation
fail_case 'removed callable workflow is detected' 'Stale in inventory: [cd-two]'

fresh
printf 'on: push\njobs:\n  fixture:\n    steps:\n      - run: echo workflow_call\n' >"$automation/.github/workflows/ci-one.yml"
publish_automation
pass_case 'ordinary namesake and script text cannot create a callable workflow'
printf 'on: workflow_call\n' >"$automation/.github/workflows/ci-one.yml"
publish_automation
fail_case 'duplicate callable basenames are rejected' 'Duplicate reusable workflow basename: ci-one'

for input in 'on: [' 'on: 23' 'on: [push, 23]'; do
  fresh
  printf '%s\n' "$input" >"$automation/.github/workflows/ordinary.yaml"
  publish_automation
  fail_case "invalid pinned workflow triggers: $input" 'Cannot parse workflow triggers'
done

fresh
record_pin 1111111111111111111111111111111111111111
fail_case 'missing pinned source cannot use the checkout silently' 'Pinned shared automation tree is unavailable locally'

fresh
rm -rf -- "$automation"
fail_case 'missing automation checkout' 'Shared automation checkout not found'

fresh
mv "$site" "$root/separate-website"
site="$root/separate-website"
inventory="$site/$inventory_path"
pass_case 'the explicit site checkout supplies the inventory'
site="$root/missing-site"
fail_case 'a missing explicit site checkout cannot use another checkout' 'Projects inventory not found'

for category in action workflow submodule product; do
  fresh
  sed -i.bak "/^$category /d" "$inventory"
  fail_case "missing $category inventory" 'Invalid Projects inventory'
done

for entry in 'action alpha' 'workflow ci-one' 'submodule apps/demo section' 'submodule apps/bad sectoin' 'submodule apps/bad' 'product ksail'; do
  fresh
  printf '%s\n' "$entry" >>"$inventory"
  fail_case "duplicate or invalid entry: $entry" 'Invalid Projects inventory'
done

for disposition in section grouped infra omitted; do
  fresh
  sed -i.bak "s|submodule apps/demo grouped|submodule apps/demo $disposition|" "$inventory"
  pass_case "supported submodule disposition: $disposition"
done

fresh
printf '[submodule "new"]\n  path = apps/new\n  url = https://example.invalid/new\n' >>"$root/.gitmodules"
fail_case 'uncurated submodule path is detected' 'Submodule representation drift'

fresh
printf '[{"repository":".github"}]\n' >"$site/src/data/public-products.json"
fail_case 'public product removal is detected' 'Public product catalogue drift'

fresh
rm -- "$site/src/data/public-products.json"
fail_case 'missing public catalogue fails closed' 'Public product catalogue not found'

fresh
printf '[{"repository":"ksail"},{"repository":"ksail"}]\n' >"$site/src/data/public-products.json"
fail_case 'duplicated public catalogue entries fail closed' 'Cannot read the public product catalogue'

for name in reusable-workflows actions maintenance; do
  fresh
  printf '%s\n' "https://github.com/DEVANTLER-TECH/$name.git" >"$site/web/src/links.txt"
  fail_case "retired repository link is caught in Svelte source: $name" 'Retired-repo link'
  fresh
  printf '%s\n' "https://github.com/devantler-tech/$name#history" >"$site/src/content/reference.md"
  fail_case "retired repository fragment is caught in public content: $name" 'Retired-repo link'
  fresh
  printf '%s\n' "https://github.com/devantler-tech/$name-example" >"$site/web/src/links.txt"
  pass_case "similarly named repository is allowed: $name"
  fresh
  printf '[{"repository":".github"},{"repository":"ksail"},{"repository":"%s"}]\n' "$name" >"$site/src/data/public-products.json"
  printf 'product %s\n' "$name" >>"$inventory"
  fail_case "generated catalogue URL still rejects retired repository: $name" 'the public catalogue generates a link'
done

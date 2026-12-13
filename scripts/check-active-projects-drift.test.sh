#!/usr/bin/env bash
#
# Self-test for check-active-projects-drift.sh — proves the drift guard PASSES a
# fully-consistent fixture and FAILS each individual drift scenario, asserting on
# the guard's actual error so every case pins its OWN branch (a refactor that
# made one check's failure get mis-attributed to another's message would be
# caught here). Covered failure branches: a missing marker for each of the three
# markers that have one (actions-dirs, reusable-workflows-count,
# reusable-workflows-names, projects-submodules), the count tripwire for Actions
# and Reusable Workflows, the set-equality mismatch for all four checks (Actions,
# Reusable Workflows, Submodules, Templates page — both directions for Templates),
# and the hard die_missing guard fired when a required submodule/file is absent
# (distinct from drift: it exits with a "is the submodule checked out?" error
# rather than a drift message). Run in CI so the guard's correctness is
# continuously verified — a refactor that silently weakens any check is caught
# here, not in production drift.
#
# The guard reads its repo root from $GITHUB_WORKSPACE (falling back to the
# checkout when unset), so every case points it at a self-contained fixture tree
# under a tempdir — the test needs no submodule checkout and never touches the
# real repo.
set -Eeuo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
guard="$here/check-active-projects-drift.sh"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

fail=0

pass_case() { # name root
  if GITHUB_WORKSPACE="$2" bash "$guard" >/dev/null 2>&1; then
    printf '  ✅ %s — passed as expected\n' "$1"
  else
    printf '  ❌ %s — expected PASS but the guard FAILED\n' "$1"; fail=1
  fi
}

# Assert the guard FAILS *and* its combined stdout+stderr contains the expected
# literal marker substring — so the case proves it tripped its own branch, not
# merely that something somewhere failed.
fail_match() { # name root expected-substring
  local out
  if out="$(GITHUB_WORKSPACE="$2" bash "$guard" 2>&1)"; then
    printf '  ❌ %s — expected FAIL but the guard PASSED\n' "$1"; fail=1
  elif grep -qF -- "$3" <<<"$out"; then
    printf '  ✅ %s — failed on the expected branch\n' "$1"
  else
    printf '  ❌ %s — FAILED but not on the expected branch (wanted: %s)\n' "$1" "$3"; fail=1
  fi
}

# Build a fully-consistent maintained catalogue: three composite actions and
# three callable workflows, plus ordinary workflows the guard must ignore.
# Three submodules and the current public sources complete the fixture.
build_fixture() {
  local root="$1"
  rm -rf "$root"
  local mdx_dir="$root/src/content/docs/projects"
  local actions_dir="$root/github/devantler-tech/.github-public/actions"
  local rw_dir="$root/github/devantler-tech/.github-public/.github/workflows"
  local current="$root/github/devantler-tech/.github-public"
  mkdir -p "$mdx_dir" "$actions_dir/alpha" "$actions_dir/beta" "$rw_dir"
  mkdir -p "$current/actions/current-alpha" "$current/.github/workflows"
  printf 'name: current-alpha\n' > "$current/actions/current-alpha/action.yml"
  printf 'on: [push, workflow_call]\n' > "$current/.github/workflows/current-ci.yml"
  printf 'on: push\n' > "$current/.github/workflows/ordinary.yaml"
  mkdir -p "$root/src/data" "$root/web/src/routes"
  printf '[{"repository":".github"},{"repository":"foo-template"}]\n' > "$root/src/data/public-products.json"

  printf 'name: alpha\n' > "$actions_dir/alpha/action.yaml"
  printf 'name: beta\n'  > "$actions_dir/beta/action.yaml"

  printf 'on:\n  workflow_call:\n' > "$rw_dir/ci-one.yaml"
  printf 'on:\n  workflow_call:\n' > "$rw_dir/cd-two.yaml"
  # The actions repo's own CI lives in the same directory; the guard must only
  # count workflow_call workflows, so this file must NOT enter the set.
  printf 'on:\n  push:\n' > "$rw_dir/repo-ci.yaml"

  cat > "$root/.gitmodules" <<'EOF'
[submodule "automation"]
	path = github/devantler-tech/.github-public
	url = https://github.com/devantler-tech/.github.git
[submodule "bar"]
	path = applications/bar
	url = https://github.com/devantler-tech/bar.git
[submodule "foo-template"]
	path = templates/foo-template
	url = https://github.com/devantler-tech/foo-template.git
EOF

  cat > "$mdx_dir/active.mdx" <<'EOF'
---
title: Active Projects
---

<div class="projects-page">

{/* projects-submodules: applications/bar=grouped,github/devantler-tech/.github-public=section,templates/foo-template=omitted */}
{/* public-products: .github,foo-template */}

## [⚡ Actions](https://github.com/devantler-tech/.github)

- alpha — first action
- beta — second action
- current-alpha — maintained action with alternative metadata extension

{/* actions-dirs: alpha,beta,current-alpha */}

## [☯️ Platform](https://github.com/devantler-tech/platform)

## 🔄 Reusable Workflows

- CI bucket
- CD bucket

{/* reusable-workflows-count: 3 */}
{/* reusable-workflows-names: cd-two,ci-one,current-ci */}

</div>
EOF
}

# Path to the fixture's active.mdx — every drift case mutates this file.
mdx_path() { printf '%s/src/content/docs/projects/active.mdx' "$1"; }

# 0. fully-consistent fixture → pass (the happy path; guards against a guard
#    that fails-closed on a correct page).
good="$tmp/good"; build_fixture "$good"
pass_case "fully-consistent fixture" "$good"

# 1. Actions: marker absent → missing-marker branch.
c="$tmp/actions-missing-marker"; build_fixture "$c"
sed -i.bak '/actions-dirs:/d' "$(mdx_path "$c")"
fail_match "Actions: missing actions-dirs marker" "$c" \
  "Missing 'actions-dirs: a,b,c' marker"

# 2. Actions: a fourth action dir but the bullets/marker still list three →
#    bullet-count tripwire fires.
c="$tmp/actions-count"; build_fixture "$c"
mkdir -p "$c/github/devantler-tech/.github-public/actions/gamma"
printf 'name: gamma\n' > "$c/github/devantler-tech/.github-public/actions/gamma/action.yaml"
fail_match "Actions: count tripwire (4 dirs, 3 bullets)" "$c" \
  "composite action(s) in the maintained catalogue but"

# 3. Actions: count matches but a marker name is renamed → set-equality fires.
c="$tmp/actions-set"; build_fixture "$c"
sed -i.bak 's/actions-dirs: alpha,beta,current-alpha/actions-dirs: alpha,gamma,current-alpha/' "$(mdx_path "$c")"
fail_match "Actions: set mismatch (marker renames beta→gamma)" "$c" \
  "the 'actions-dirs' marker does not match"

# 4. Reusable Workflows: count marker absent → missing-marker branch.
c="$tmp/rw-missing-count"; build_fixture "$c"
sed -i.bak '/reusable-workflows-count:/d' "$(mdx_path "$c")"
fail_match "Reusable Workflows: missing reusable-workflows-count marker" "$c" \
  "Missing 'reusable-workflows-count: N'"

# 5. Reusable Workflows: names marker absent (count present) → missing-names branch.
c="$tmp/rw-missing-names"; build_fixture "$c"
sed -i.bak '/reusable-workflows-names:/d' "$(mdx_path "$c")"
fail_match "Reusable Workflows: missing reusable-workflows-names marker" "$c" \
  "Missing 'reusable-workflows-names: a,b,c'"

# 6. Reusable Workflows: count marker disagrees with the live workflow count.
c="$tmp/rw-count"; build_fixture "$c"
sed -i.bak 's/reusable-workflows-count: 3/reusable-workflows-count: 4/' "$(mdx_path "$c")"
fail_match "Reusable Workflows: count tripwire (marker 4, live 3)" "$c" \
  "but the marker declares"

# 7. Reusable Workflows: count matches but a name is renamed → set-equality fires.
c="$tmp/rw-set"; build_fixture "$c"
sed -i.bak 's/reusable-workflows-names: cd-two,ci-one,current-ci/reusable-workflows-names: cd-three,ci-one,current-ci/' \
  "$(mdx_path "$c")"
fail_match "Reusable Workflows: set mismatch (marker renames cd-two→cd-three)" "$c" \
  "'reusable-workflows-names' marker does not match"

# 8. Submodules: marker absent → missing-marker branch.
c="$tmp/submodule-missing-marker"; build_fixture "$c"
sed -i.bak '/projects-submodules:/d' "$(mdx_path "$c")"
fail_match "Submodules: missing projects-submodules marker" "$c" \
  "Missing 'projects-submodules: path=disposition,...'"

# 9. Submodules: a new submodule in .gitmodules not recorded in the marker →
#    submodule set-equality fires.
c="$tmp/submodule-set"; build_fixture "$c"
cat >> "$c/.gitmodules" <<'EOF'
[submodule "newthing"]
	path = applications/newthing
	url = https://github.com/devantler-tech/newthing.git
EOF
fail_match "Submodules: unrecorded new submodule" "$c" \
  "Submodule drift: the 'projects-submodules' marker does not match"

# 10. Retired Templates page: the site no longer has template guides (#697), so
#     the old `=templates-page` disposition fails closed instead of promising a
#     page that does not exist.
c="$tmp/templates-page-retired"; build_fixture "$c"
sed -i.bak 's#templates/foo-template=omitted#templates/foo-template=templates-page#' "$(mdx_path "$c")"
fail_match "Submodules: retired templates-page disposition fails closed" "$c" \
  "Invalid projects-submodules disposition"

# 12. die_missing: a required submodule is absent → hard error (exit 1 with the
#     "is the submodule checked out?" message), distinct from a drift failure.
c="$tmp/missing-submodule"; build_fixture "$c"
rm -rf "$c/github/devantler-tech/.github-public/actions"
fail_match "die_missing: actions submodule not checked out" "$c" \
  "maintained automation actions not found"

# 13. The public homepage rejects retired repository links (monorepo#1813).
c="$tmp/retired-link"; build_fixture "$c"
printf '<a href="https://github.com/devantler-tech/reusable-workflows">Source</a>\n' > "$c/web/src/routes/+page.svelte"
fail_match "retired-repo link on the Svelte homepage" "$c" \
  "Retired-repo link"

c="$tmp/public-products-set"; build_fixture "$c"
printf '[{"repository":"foo-template"}]\n' > "$c/src/data/public-products.json"
fail_match "Public catalogue: removed product cannot leave inventory stale" "$c" "Public product catalogue drift"

c="$tmp/public-products-missing"; build_fixture "$c"
rm "$c/src/data/public-products.json"
fail_match "Public catalogue: missing source fails closed" "$c" "Public product catalogue not found"

c="$tmp/public-products-marker"; build_fixture "$c"
sed -i.bak '/public-products:/d' "$(mdx_path "$c")"
fail_match "Public catalogue: missing inventory fails closed" "$c" "Public product catalogue drift"

c="$tmp/extracted-site"; build_fixture "$c"
mkdir -p "$c/site"
cp -R "$c/src" "$c/web" "$c/site"
mv "$c/src" "$c/unused-src"
if GITHUB_WORKSPACE="$c" SITE_ROOT="$c/site" bash "$guard" >/dev/null 2>&1; then
  printf '  ✅ Extracted site: explicit source root preserves real portfolio joins\n'
else
  printf '  ❌ Extracted site: separate source root was not used\n'; fail=1
fi

c="$tmp/extracted-source-missing"; build_fixture "$c"
if out="$(GITHUB_WORKSPACE="$c" SITE_ROOT="$c/absent-site" bash "$guard" 2>&1)"; then
  printf '  ❌ Extracted site: missing explicit source root silently fell back\n'; fail=1
elif grep -qF "$c/absent-site/src/content/docs/projects/active.mdx" <<<"$out"; then
  printf '  ✅ Extracted site: missing source fails on the selected source root\n'
else
  printf '  ❌ Extracted site: missing source failed on an unrelated root\n'; fail=1
fi

# Both extensions are GitHub workflow files; include reusable .yml files while
# ignoring ordinary CI files regardless of their extension.
c="$tmp/workflow-mixed-extension"; build_fixture "$c"
mv "$c/github/devantler-tech/.github-public/.github/workflows/ci-one.yaml" "$c/github/devantler-tech/.github-public/.github/workflows/ci-one.yml"
pass_case "Reusable Workflows: mixed YAML extensions are counted" "$c"

c="$tmp/workflow-yml-only"; build_fixture "$c"
for name in ci-one cd-two repo-ci; do
  mv "$c/github/devantler-tech/.github-public/.github/workflows/$name.yaml" "$c/github/devantler-tech/.github-public/.github/workflows/$name.yml"
done
pass_case "Reusable Workflows: a .yml-only directory is counted" "$c"

c="$tmp/workflow-yml-added"; build_fixture "$c"
printf 'on:\n  workflow_call:\n' > "$c/github/devantler-tech/.github-public/.github/workflows/new-call.yml"
fail_match "Reusable Workflows: unlisted .yml trips count drift" "$c" "4 reusable (workflow_call) workflow(s)"

c="$tmp/workflow-yml-renamed"; build_fixture "$c"
mv "$c/github/devantler-tech/.github-public/.github/workflows/ci-one.yaml" "$c/github/devantler-tech/.github-public/.github/workflows/renamed.yml"
fail_match "Reusable Workflows: a .yml rename trips set drift" "$c" "'reusable-workflows-names' marker does not match"

c="$tmp/workflow-yml-ordinary"; build_fixture "$c"
printf 'on:\n  push:\n' > "$c/github/devantler-tech/.github-public/.github/workflows/ordinary-ci.yml"
pass_case "Reusable Workflows: ordinary .yml CI is ignored" "$c"

# The markers intentionally use extensionless names. Two callable files with the
# same basename cannot be represented honestly and must not collapse into one.
c="$tmp/workflow-callable-basename-collision"; build_fixture "$c"
cp "$c/github/devantler-tech/.github-public/.github/workflows/ci-one.yaml" "$c/github/devantler-tech/.github-public/.github/workflows/ci-one.yml"
fail_match "Reusable Workflows: callable basename collision fails closed" "$c" "Duplicate reusable workflow basename: ci-one"

c="$tmp/current-callable-basename-collision"; build_fixture "$c"
cp "$c/github/devantler-tech/.github-public/.github/workflows/current-ci.yml" "$c/github/devantler-tech/.github-public/.github/workflows/current-ci.yaml"
fail_match "Current automation: callable basename collision fails closed" "$c" "Duplicate reusable workflow basename: current-ci"

c="$tmp/workflow-ordinary-basename-collision"; build_fixture "$c"
printf 'on: push\n' > "$c/github/devantler-tech/.github-public/.github/workflows/ci-one.yml"
pass_case "Reusable Workflows: ordinary namesake does not add a callable workflow" "$c"

c="$tmp/current-ordinary-basename-collision"; build_fixture "$c"
printf 'on: push\n' > "$c/github/devantler-tech/.github-public/.github/workflows/current-ci.yaml"
pass_case "Current automation: ordinary namesake does not add a callable workflow" "$c"

# GitHub accepts scalar, sequence and mapping event declarations. These literal
# fixtures catch omitted reusable workflows without mirroring the parser.
for form in scalar flow-list block-list flow-map quoted-key; do
  c="$tmp/workflow-event-$form"; build_fixture "$c"
  workflow="$c/github/devantler-tech/.github-public/.github/workflows/ci-one.yaml"
  case "$form" in
    scalar) printf 'on: workflow_call\n' > "$workflow" ;;
    flow-list) printf 'on: [push, workflow_call]\n' > "$workflow" ;;
    block-list) printf 'on:\n  - push\n  - workflow_call\n' > "$workflow" ;;
    flow-map) printf 'on: {workflow_call: {}}\n' > "$workflow" ;;
    quoted-key) printf '"on": workflow_call\n' > "$workflow" ;;
  esac
  pass_case "Reusable Workflows: $form event declaration is counted" "$c"
done

c="$tmp/workflow-nested-key"; build_fixture "$c"
printf 'on: push\nenv:\n  workflow_call: false\n' > "$c/github/devantler-tech/.github-public/.github/workflows/ordinary.yml"
pass_case "Reusable Workflows: a key outside on is ignored" "$c"

c="$tmp/workflow-script-text"; build_fixture "$c"
printf 'on: push\njobs:\n  example:\n    steps:\n      - run: |\n          workflow_call: not-an-event\n' > "$c/github/devantler-tech/.github-public/.github/workflows/ordinary.yml"
pass_case "Reusable Workflows: script text is not an event" "$c"

c="$tmp/workflow-unlisted-scalar"; build_fixture "$c"
printf 'on: workflow_call\n' > "$c/github/devantler-tech/.github-public/.github/workflows/new-call.yml"
fail_match "Reusable Workflows: an unlisted scalar event trips drift" "$c" "4 reusable (workflow_call) workflow(s)"

c="$tmp/workflow-malformed-yaml"; build_fixture "$c"
printf 'on: [workflow_call\n' > "$c/github/devantler-tech/.github-public/.github/workflows/ci-one.yaml"
fail_match "Reusable Workflows: malformed YAML fails closed" "$c" "Cannot parse workflow triggers"

c="$tmp/workflow-invalid-events"; build_fixture "$c"
printf 'on: 42\n' > "$c/github/devantler-tech/.github-public/.github/workflows/ci-one.yaml"
fail_match "Reusable Workflows: invalid event shape fails closed" "$c" "Cannot parse workflow triggers"

# Maintained building blocks are checked for additions, removals and renames.
c="$tmp/current-action-added"; build_fixture "$c"
mkdir -p "$c/github/devantler-tech/.github-public/actions/new-action"
printf 'name: new-action\n' > "$c/github/devantler-tech/.github-public/actions/new-action/action.yaml"
fail_match "Current automation: new action trips inventory drift" "$c" "Actions list drift"

c="$tmp/current-action-removed"; build_fixture "$c"
rm "$c/github/devantler-tech/.github-public/actions/current-alpha/action.yml"
fail_match "Current automation: removed action trips inventory drift" "$c" "Actions list drift"

c="$tmp/current-workflow-renamed"; build_fixture "$c"
mv "$c/github/devantler-tech/.github-public/.github/workflows/current-ci.yml" "$c/github/devantler-tech/.github-public/.github/workflows/renamed.yaml"
fail_match "Current automation: renamed workflow trips inventory drift" "$c" "Reusable Workflows drift"

c="$tmp/current-workflow-added"; build_fixture "$c"
printf 'on: workflow_call\n' > "$c/github/devantler-tech/.github-public/.github/workflows/new-call.yml"
fail_match "Current automation: scalar reusable workflow trips drift" "$c" "Reusable Workflows drift"

c="$tmp/current-workflow-invalid"; build_fixture "$c"
printf 'on: [workflow_call\n' > "$c/github/devantler-tech/.github-public/.github/workflows/current-ci.yml"
fail_match "Current automation: malformed workflow fails closed" "$c" "Cannot parse workflow triggers"

c="$tmp/current-marker-missing"; build_fixture "$c"
sed -i.bak '/actions-dirs:/d' "$(mdx_path "$c")"
fail_match "Current automation: missing inventory fails closed" "$c" "Missing 'actions-dirs: a,b,c' marker"

c="$tmp/current-checkout-missing"; build_fixture "$c"
rm -rf "$c/github/devantler-tech/.github-public"
fail_match "Current automation: missing checkout fails closed" "$c" "maintained automation actions not found"

# Action.yml files are equally valid, including an extension-only rename.
c="$tmp/action-mixed-extension"; build_fixture "$c"
mv "$c/github/devantler-tech/.github-public/actions/alpha/action.yaml" "$c/github/devantler-tech/.github-public/actions/alpha/action.yml"
pass_case "Actions: mixed metadata extensions are counted" "$c"

c="$tmp/action-yml-only"; build_fixture "$c"
for name in alpha beta; do
  mv "$c/github/devantler-tech/.github-public/actions/$name/action.yaml" "$c/github/devantler-tech/.github-public/actions/$name/action.yml"
done
pass_case "Actions: a .yml-only inventory is counted" "$c"

c="$tmp/action-yml-added"; build_fixture "$c"
mkdir -p "$c/github/devantler-tech/.github-public/actions/gamma"
printf 'name: gamma\n' > "$c/github/devantler-tech/.github-public/actions/gamma/action.yml"
fail_match "Actions: unlisted .yml trips count drift" "$c" "4 composite action(s)"

c="$tmp/action-yml-renamed"; build_fixture "$c"
mv "$c/github/devantler-tech/.github-public/actions/alpha" "$c/github/devantler-tech/.github-public/actions/gamma"
mv "$c/github/devantler-tech/.github-public/actions/gamma/action.yaml" "$c/github/devantler-tech/.github-public/actions/gamma/action.yml"
fail_match "Actions: a .yml rename trips set drift" "$c" "'actions-dirs' marker does not match"

# Correct paths cannot hide an absent, misspelled or partially parsed disposition.
c="$tmp/disposition-multiline-comment"; build_fixture "$c"
sed -i.bak '/projects-submodules:/s# \*/}##' "$(mdx_path "$c")"
sed -i.bak '/projects-submodules:/a\
  Inventory explanation.\
*/}' "$(mdx_path "$c")"
pass_case "Submodules: multiline comment preserves the complete inventory" "$c"

for disposition in sectoin '' '=section' 'section!ignored' 'section=infra'; do
  c="$tmp/disposition-${disposition:-missing}"; build_fixture "$c"
  sed -i.bak "s#applications/bar=grouped#applications/bar=$disposition#" "$(mdx_path "$c")"
  fail_match "Submodules: invalid disposition '$disposition' fails closed" "$c" "Invalid projects-submodules disposition"
done

c="$tmp/disposition-no-equals"; build_fixture "$c"
sed -i.bak 's#applications/bar=grouped#applications/bar#' "$(mdx_path "$c")"
fail_match "Submodules: missing disposition assignment fails closed" "$c" "Invalid projects-submodules disposition"

c="$tmp/disposition-empty-entry"; build_fixture "$c"
sed -i.bak 's#applications/bar=grouped,#applications/bar=grouped,,#' "$(mdx_path "$c")"
fail_match "Submodules: an empty entry fails closed" "$c" "Invalid projects-submodules disposition"

c="$tmp/disposition-duplicate-marker"; build_fixture "$c"
sed -i.bak '/projects-submodules:/p' "$(mdx_path "$c")"
fail_match "Submodules: duplicate inventory fails closed" "$c" "Invalid projects-submodules disposition"

c="$tmp/disposition-duplicate-path"; build_fixture "$c"
sed -i.bak 's#applications/bar=grouped,#applications/bar=grouped,applications/bar=infra,#' "$(mdx_path "$c")"
fail_match "Submodules: conflicting duplicate path fails closed" "$c" "Invalid projects-submodules disposition"

c="$tmp/disposition-same-line-markers"; build_fixture "$c"
sed -i.bak 's#{/\* projects-submodules: #{/* projects-submodules: applications/bar=sectoin */} {/* projects-submodules: #' "$(mdx_path "$c")"
fail_match "Submodules: another marker on the same line cannot hide invalid entries" "$c" "Invalid projects-submodules disposition"

for disposition in section grouped infra omitted; do
  c="$tmp/disposition-valid-$disposition"; build_fixture "$c"
  sed -i.bak "s#applications/bar=grouped#applications/bar=$disposition#" "$(mdx_path "$c")"
  pass_case "Submodules: supported '$disposition' is accepted" "$c"
done

# Public business components/data and repository-derived URLs are rendered too.
c="$tmp/retired-business-component"; build_fixture "$c"
mkdir -p "$c/src/components/business"
printf '<a href="https://github.com/devantler-tech/reusable-workflows">Source</a>\n' > "$c/src/components/business/ProjectsPage.astro"
fail_match "Retired links: business component cannot bypass guard" "$c" "Retired-repo link"

c="$tmp/retired-business-data"; build_fixture "$c"
printf '{"source":"https://github.com/devantler-tech/reusable-workflows"}\n' > "$c/src/data/example.json"
fail_match "Retired links: public data cannot bypass guard" "$c" "Retired-repo link"

c="$tmp/retired-catalogue-slug"; build_fixture "$c"
printf '[{"repository":".github"},{"repository":"foo-template"},{"repository":"reusable-workflows"}]\n' > "$c/src/data/public-products.json"
sed -i.bak 's/public-products: .github,foo-template/public-products: .github,foo-template,reusable-workflows/' "$(mdx_path "$c")"
fail_match "Retired links: a generated catalogue URL cannot bypass guard" "$c" "Retired-repo link"

# Retired catalogue source must not be required by a maintained portfolio check.
c="$tmp/retired-checkout-absent"; build_fixture "$c"
rm -rf "$c/github/devantler-tech/github-actions"
pass_case "Maintained automation: retired checkout is absent" "$c"

for marker in actions-dirs reusable-workflows-count reusable-workflows-names; do
  c="$tmp/duplicate-$marker"; build_fixture "$c"
  grep -F "$marker:" "$(mdx_path "$c")" >> "$c/duplicate-marker"
  cat "$c/duplicate-marker" >> "$(mdx_path "$c")"
  fail_match "Maintained automation: duplicate $marker is rejected" "$c" "inventory must occur exactly once"
done

c="$tmp/retired-checkout-cannot-mask"; build_fixture "$c"
mkdir -p "$c/github/devantler-tech/github-actions/actions"
cp -R "$c/github/devantler-tech/.github-public/actions/." "$c/github/devantler-tech/github-actions/actions/"
mv "$c/github/devantler-tech/.github-public/actions/alpha" "$c/github/devantler-tech/.github-public/actions/renamed"
fail_match "Maintained automation: stale retired checkout cannot mask a rename" "$c" "'actions-dirs' marker does not match"

for repository in actions maintenance; do
  c="$tmp/retired-$repository"; build_fixture "$c"
  printf '<a href="https://github.com/devantler-tech/%s">Retired source</a>\n' "$repository" > "$c/src/content/docs/reference.md"
  fail_match "Retired links: $repository is rejected" "$c" "Retired-repo link"
done

for repository in actions maintenance reusable-workflows; do
  for suffix in -runner _helpers .tools; do
    c="$tmp/similar-$repository-$suffix"; build_fixture "$c"
    printf '<a href="https://github.com/devantler-tech/%s%s">Independent source</a>\n' \
      "$repository" "$suffix" > "$c/src/content/docs/reference.md"
    pass_case "Retired links: distinct $repository$suffix is accepted" "$c"
  done
  for suffix in /tree/main '?tab=readme-ov-file' '#usage' .git; do
    c="$tmp/boundary-$repository-${suffix//[^a-zA-Z0-9]/_}"; build_fixture "$c"
    printf '<a href="https://github.com/devantler-tech/%s%s">Retired source</a>\n' \
      "$repository" "$suffix" > "$c/src/content/docs/reference.md"
    fail_match "Retired links: $repository$suffix is rejected" "$c" "Retired-repo link"
  done
done

if [ "$fail" -ne 0 ]; then
  printf '❌ active-projects drift-guard self-test FAILED\n' >&2
  exit 1
fi
printf '✅ active-projects drift-guard self-test passed\n'

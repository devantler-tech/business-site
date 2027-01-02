#!/usr/bin/env bash
# Test our verifier boundaries; registry and public API calls are external fixtures.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
scratch="$(mktemp -d)"
trap 'rm -rf "$scratch"' EXIT
# Report the broken verifier boundary; the EXIT trap removes only this fixture's scratch tree.
fail() {
  printf 'runtime verification: FAIL — %s\n' "$*" >&2
  exit 1
}
mkdir -p "$scratch/bin" "$scratch/runner" "$scratch/source/deploy" "$scratch/source/.github/workflows" "$scratch/source/.runtime-publisher/.github/scripts"
cp -R "$root/deploy/." "$scratch/source/deploy/"
readonly caller=.github/workflows/publish-runtime.yaml
cp "$root/$caller" "$scratch/source/$caller"
readonly source=0123456789abcdef0123456789abcdef01234567
readonly image=sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
readonly manifests=sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc
readonly public=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
# The repository signs its own releases: the only accepted publisher is this release
# workflow on the release tag under test.
readonly workflow="devantler-tech/business-site/$caller@refs/tags/v1.2.3"
cat >"$scratch/source/.runtime-publisher/.github/scripts/prepare-prebuilt-webapp.sh" <<'FIXTURE'
#!/usr/bin/env bash
set -euo pipefail
[[ "$REPOSITORY" == devantler-tech/business-site && "$SOURCE_SHA" == 0123456789abcdef0123456789abcdef01234567 &&
   "$APP_NAME" == business-site && "$DEPLOY_PATH" == deploy/base &&
   "$PREBUILT_CI_AUTH_MODE" == job-token && "$PREBUILT_CI_READ_TOKEN" == fixture-read-token &&
   "$PREBUILT_IMAGE_DIGEST" == "sha256:$(printf 'b%.0s' {1..64})" &&
   "$PREBUILT_PUBLIC_DIGEST" == "$(printf 'a%.0s' {1..64})" && "$PREBUILT_CI_RUN_ID" == 123 && "$PREBUILT_CI_RUN_ATTEMPT" == 2 ]]
[[ "${ORIGIN_FAIL:-false}" == false ]] || exit 1
PREBUILT_IMAGE="ghcr.io/devantler-tech/business-site@$PREBUILT_IMAGE_DIGEST" yq -i '.spec.image=strenv(PREBUILT_IMAGE)' "$DEPLOY_PATH/webapp.yaml"
printf 'digest=%s\n' "$PREBUILT_IMAGE_DIGEST" >> "$GITHUB_OUTPUT"
FIXTURE
cat >"$scratch/bin/gh" <<'FIXTURE'
#!/usr/bin/env bash
set -euo pipefail
[[ "$#" == 4 && "$1" == api && "$2" == --hostname && "$3" == github.com ]] || exit 97
case "$4" in
  repos/devantler-tech/business-site/actions/runs/123)
    jq -n --arg source "$SOURCE_SHA" --argjson attempt "${CI_ATTEMPT:-2}" '{id:123,run_attempt:$attempt,event:"push",head_sha:$source,head_branch:"main",path:".github/workflows/ci.yaml",status:"completed",conclusion:"success",repository:{full_name:"devantler-tech/business-site"},head_repository:{full_name:"devantler-tech/business-site"}}' ;;
  repos/devantler-tech/business-site/actions/runs/999)
    jq -n --arg source "$SOURCE_SHA" --argjson attempt "${PUBLISH_ATTEMPT:-1}" '{id:999,run_attempt:$attempt,event:"release",head_sha:$source,path:".github/workflows/publish-runtime.yaml",status:"in_progress",conclusion:null,repository:{full_name:"devantler-tech/business-site"}}' ;;
  repos/devantler-tech/business-site/releases/tags/v1.2.3)
    printf 'read\n' >> "$FIXTURE/release-reads"
    draft=${RELEASE_DRAFT:-false}
    if [[ "${WITHDRAW_AFTER_VERIFY:-false}" == true && -s "$FIXTURE/calls" ]]; then draft=true; fi
    jq -n --argjson draft "$draft" --argjson prerelease "${RELEASE_PRERELEASE:-false}" --arg published "${PUBLISHED_AT-2026-10-22T12:00:00Z}" '{tag_name:"v1.2.3",draft:$draft,prerelease:$prerelease,published_at:$published}' ;;
  repos/devantler-tech/business-site/git/ref/tags/v1.2.3)
    printf 'read\n' >> "$FIXTURE/tag-reads"
    source=${TAG_SOURCE:-$SOURCE_SHA}
    if [[ "${MOVE_AFTER_VERIFY:-false}" == true && -s "$FIXTURE/calls" ]]; then source=1123456789abcdef0123456789abcdef01234567; fi
    jq -n --arg source "$source" --arg kind "${TAG_KIND:-commit}" '{ref:"refs/tags/v1.2.3",object:{sha:$source,type:$kind}}' ;;
  repos/devantler-tech/business-site/git/tags/0123456789abcdef0123456789abcdef01234567)
    jq -n --arg source "$SOURCE_SHA" --arg kind "${TAG_TARGET_KIND:-commit}" '{sha:$source,object:{sha:$source,type:$kind}}' ;;
  *) exit 98 ;;
esac
FIXTURE
cat >"$scratch/bin/cosign" <<'FIXTURE'
#!/usr/bin/env bash
set -euo pipefail
[[ "$1" == verify && "$2" == --certificate-identity && "$3" == "https://github.com/$EXPECTED_WORKFLOW" &&
   "$4" == --certificate-oidc-issuer && "$5" == https://token.actions.githubusercontent.com ]] || exit 97
shift 5
subject=''
while (( $# > 0 )); do
  if [[ "$1" == -a && "$#" -ge 2 ]]; then shift 2; else subject=$1; shift; fi
done
printf '%s\n' "$subject" >> "$FIXTURE/calls"
case "$subject" in
  ghcr.io/devantler-tech/business-site@*) cat "$FIXTURE/image-signature.json" ;;
  ghcr.io/devantler-tech/business-site:1.2.3) cat "$FIXTURE/image-tag.json" ;;
  ghcr.io/devantler-tech/business-site/manifests@*) cat "$FIXTURE/manifests-signature.json" ;;
  ghcr.io/devantler-tech/business-site/manifests:1.2.3) cat "$FIXTURE/manifests-tag.json" ;;
  *) exit 98 ;;
esac
[[ "${VERIFY_FAIL:-false}" == false ]] || exit 1
FIXTURE
cat >"$scratch/bin/flux" <<'FIXTURE'
#!/usr/bin/env bash
set -euo pipefail
[[ "$#" == 5 && "$1" == pull && "$2" == artifact && "$3" == "oci://ghcr.io/devantler-tech/business-site/manifests@$MANIFESTS_DIGEST" && "$4" == --output ]] || exit 97
# Flux v2.9.6 requires the caller to create its extraction directory.
[[ -d "$5" && ! -L "$5" ]] || { printf 'invalid output path: directory must already exist\n' >&2; exit 1; }
cp -R "$FIXTURE/source/deploy/." "$5/"
IMAGE="ghcr.io/devantler-tech/business-site@$IMAGE_DIGEST" yq -i '.spec.image=strenv(IMAGE)' "$5/base/webapp.yaml"
case "${FOOTER_STAMP:-exact}" in
  exact) yq -i '.spec.args += ["--release-version", "1.2.3"]' "$5/base/webapp.yaml" ;;
  missing) ;;
  mismatched) yq -i '.spec.args += ["--release-version", "1.2.4"]' "$5/base/webapp.yaml" ;;
  duplicate) yq -i '.spec.args += ["--release-version", "1.2.3", "--release-version", "1.2.3"]' "$5/base/webapp.yaml" ;;
  *) exit 99 ;;
esac
[[ "${PULL_FAIL:-false}" == false ]] || exit 1
if [[ "${ALTER_MANIFEST:-false}" == true ]]; then yq -i '.spec.host="unapproved.example.invalid"' "$5/base/webapp.yaml"; fi
if [[ "${EXTRA_MEMBER:-false}" == true ]]; then printf 'unapproved\n' > "$5/extra.txt"; fi
if [[ "${EXTRA_NESTED_MEMBER:-false}" == true ]]; then printf 'unapproved\n' > "$5/prod/extra.yaml"; fi
if [[ "${EXTRA_DIRECTORY:-false}" == true ]]; then mkdir "$5/other"; fi
if [[ -n "${REINTRODUCE_OVERLAY:-}" ]]; then
  mkdir "$5/$REINTRODUCE_OVERLAY"
  cp "$5/base/kustomization.yaml" "$5/$REINTRODUCE_OVERLAY/kustomization.yaml"
fi
if [[ "${MISSING_STORE:-false}" == true ]]; then rm "$5/prod/secret-store.yaml"; fi
if [[ "${ALTER_STORE:-false}" == true ]]; then yq -i '.spec.provider.vault.auth.kubernetes.role="foreign-tenant"' "$5/prod/secret-store.yaml"; fi
if [[ "${REINTRODUCE_DISCLOSURE:-false}" == true ]]; then
  printf 'kind: ExternalSecret\n' > "$5/prod/external-secret-disclosure.yaml"
fi
if [[ "${MISSING_MIGRATION:-false}" == true ]]; then rm "$5/prod/job-portal-migration.yaml"; fi
if [[ "${ALTER_MIGRATION:-false}" == true ]]; then yq -i '.spec.template.spec.containers[0].args[1]="--migration-database-file"' "$5/prod/job-portal-migration.yaml"; fi
if [[ "${MISSING_RETENTION:-false}" == true ]]; then rm "$5/prod/cronjob-portal-retention.yaml"; fi
if [[ "${ALTER_RETENTION:-false}" == true ]]; then yq -i '.spec.schedule="* * * * *"' "$5/prod/cronjob-portal-retention.yaml"; fi
if [[ "${MISSING_NUMBERS:-false}" == true ]]; then rm "$5/prod/cronjob-weekly-numbers.yaml"; fi
if [[ "${ALTER_NUMBERS:-false}" == true ]]; then yq -i '.spec.schedule="* * * * *"' "$5/prod/cronjob-weekly-numbers.yaml"; fi
if [[ "${MISSING_CUSTOMER_CHECK:-false}" == true ]]; then rm "$5/prod/cronjob-customer-retention.yaml"; fi
if [[ "${PAUSE_CUSTOMER_CHECK:-false}" == true ]]; then yq -i '.spec.suspend=true' "$5/prod/cronjob-customer-retention.yaml"; fi
if [[ "${MISSING_CODE_CHECK:-false}" == true ]]; then rm "$5/prod/cronjob-project-code-check.yaml"; fi
if [[ "${PAUSE_CODE_CHECK:-false}" == true ]]; then yq -i '.spec.suspend=true' "$5/prod/cronjob-project-code-check.yaml"; fi
if [[ "${MISSING_BOOKKEEPER:-false}" == true ]]; then rm "$5/bookkeeper/base/cronjob.yaml"; fi
if [[ "${ALTER_BOOKKEEPER:-false}" == true ]]; then yq -i '.spec.schedule="* * * * *"' "$5/bookkeeper/base/cronjob.yaml"; fi
if [[ "${EXTRA_BOOKKEEPER_MEMBER:-false}" == true ]]; then printf 'unapproved\n' > "$5/bookkeeper/credentials/extra.yaml"; fi
if [[ "${REINTRODUCE_BOOKKEEPER_DEV:-false}" == true ]]; then
  mkdir "$5/bookkeeper/dev"
  cp "$5/bookkeeper/base/kustomization.yaml" "$5/bookkeeper/dev/kustomization.yaml"
fi
FIXTURE
chmod +x "$scratch/bin/gh" "$scratch/bin/cosign" "$scratch/bin/flux"
# Restore independent signed-subject fixtures and clear receipts/read counters between controls.
reset_fixture() {
  rm -f "$scratch/runner/runtime-publication.json"
  printf '' >"$scratch/calls"
  printf '' >"$scratch/release-reads"
  printf '' >"$scratch/tag-reads"
  jq -n --arg sha "$source" --arg image "$image" --arg manifests "$manifests" --arg public "$public" --arg workflow "$workflow" '[{
    critical:{identity:{"docker-reference":("ghcr.io/devantler-tech/business-site@"+$image)},image:{"docker-manifest-digest":$image}},
    optional:{"devantler.repository":"devantler-tech/business-site","devantler.source-sha":$sha,"devantler.source-ref":"v1.2.3","devantler.version":"1.2.3",
      "devantler.run-id":"999","devantler.run-attempt":"1","devantler.workflow-ref":$workflow,"devantler.image-digest":$image,"devantler.manifests-digest":$manifests,
      "devantler.public-digest":$public,"devantler.public-profile":"production-template","devantler.ci-run-id":"123","devantler.ci-run-attempt":"2",
      "devantler.image-producer":"https://github.com/devantler-tech/business-site/.github/workflows/ci.yaml@refs/heads/main"}}]' >"$scratch/image-signature.json"
  # Cosign v3.0.6's new-bundle transformOutput uses the exact verified reference,
  # including the tag; the independently authenticated manifest digest stays fixed.
  jq '.[0].critical.identity["docker-reference"]="ghcr.io/devantler-tech/business-site:1.2.3"' "$scratch/image-signature.json" >"$scratch/image-tag.json"
  jq --arg digest "$manifests" '.[] .critical |= {identity:{"docker-reference":("ghcr.io/devantler-tech/business-site/manifests@"+$digest)},image:{"docker-manifest-digest":$digest}}' "$scratch/image-signature.json" >"$scratch/manifests-signature.json"
  jq '.[0].critical.identity["docker-reference"]="ghcr.io/devantler-tech/business-site/manifests:1.2.3"' "$scratch/manifests-signature.json" >"$scratch/manifests-tag.json"
}
# Run the real final verifier with only external registry/API operations replaced at PATH.
verify() {
  (cd "$scratch/source" && env PATH="$scratch/bin:$PATH" FIXTURE="$scratch" RUNNER_TEMP="$scratch/runner" \
    GITHUB_REPOSITORY=devantler-tech/business-site GITHUB_SHA="$source" GITHUB_REF=refs/tags/v1.2.3 GITHUB_STEP_SUMMARY= \
    GITHUB_RUN_ID=999 GITHUB_RUN_ATTEMPT=1 PUBLISHER_RUN_ATTEMPT=1 SOURCE_SHA="$source" VERSION=1.2.3 IMAGE_DIGEST="$image" \
    MANIFESTS_DIGEST="$manifests" PUBLIC_DIGEST="$public" ORIGINAL_CI_RUN_ID=123 ORIGINAL_CI_RUN_ATTEMPT=2 \
    EXPECTED_WORKFLOW="$workflow" "$@" bash "$root/scripts/verify-runtime-publication.sh") >"$scratch/stdout" 2>"$scratch/stderr"
}
# Run the real origin adapter against an isolated deployment and an explicit verifier outcome.
origin() {
  (cd "$scratch/source" && env RUNNER_TEMP="$scratch/runner" SOURCE_SHA="$source" IMAGE_DIGEST="$image" \
    PREBUILT_CI_AUTH_MODE=job-token PREBUILT_CI_READ_TOKEN=fixture-read-token \
    PUBLIC_DIGEST="$public" ORIGINAL_CI_RUN_ID=123 ORIGINAL_CI_RUN_ATTEMPT=2 "$@" \
    bash "$root/scripts/verify-runtime-origin.sh") >"$scratch/stdout" 2>"$scratch/stderr"
}
cp "$scratch/source/deploy/base/webapp.yaml" "$scratch/original.yaml"
origin || fail 'original-image verification did not complete'
cmp "$scratch/original.yaml" "$scratch/source/deploy/base/webapp.yaml" || fail 'original verifier mutated the source deployment'
if origin ORIGIN_FAIL=true; then fail 'original cryptographic verifier failure was suppressed'; fi
if origin PREBUILT_CI_READ_TOKEN=; then fail 'missing verifier CI credential was accepted'; fi
readonly summary="$scratch/step-summary.md"
touch "$summary"
reset_fixture
verify GITHUB_STEP_SUMMARY="$summary" || fail 'the independently signed matching immutable subjects and version aliases must verify'
[[ "$(wc -l <"$scratch/calls" | tr -d ' ')" == 4 ]] || fail 'both immutable subjects and both version aliases must be read'
[[ "$(wc -l <"$scratch/release-reads" | tr -d ' ')" == 2 && "$(wc -l <"$scratch/tag-reads" | tr -d ' ')" == 2 ]] || fail 'current release and tag must be checked before and after registry reads'
jq -e --arg source "$source" --arg image "ghcr.io/devantler-tech/business-site@$image" --arg manifests "ghcr.io/devantler-tech/business-site/manifests@$manifests" '
  .sourceRevision==$source and .image==$image and .manifests==$manifests and .version=="1.2.3" and
  .publicationRunId=="999" and .publicationRunAttempt=="1" and .ciRunId=="123" and .ciRunAttempt=="2"
' "$scratch/runner/runtime-publication.json" >/dev/null || fail 'verified receipt does not identify the pair'
jq -r '"## Verified runtime publication\n\n- Version `v\(.version)`\n- Source revision `\(.sourceRevision)`\n- Immutable image `\(.image)`"' \
  "$scratch/runner/runtime-publication.json" >"$scratch/expected-summary.md"
diff -u "$scratch/expected-summary.md" "$summary" || fail 'step summary does not match the verified receipt'
grep -A4 -Fx '## Verified runtime publication' "$scratch/stdout" >"$scratch/log-summary.md" ||
  fail 'verification log does not show the published release'
diff -u "$scratch/expected-summary.md" "$scratch/log-summary.md" || fail 'verification log does not match the verified receipt'
cp "$scratch/runner/runtime-publication.json" "$scratch/expected-receipt.json"
reset_fixture
verify GITHUB_STEP_SUMMARY="$scratch/runner" || fail 'an invalid step summary path prevented successful verification'
cmp "$scratch/expected-receipt.json" "$scratch/runner/runtime-publication.json" || fail 'an invalid step summary path changed the verified receipt'
for overlay in dev practice practice-job; do
  reset_fixture
  if verify "REINTRODUCE_OVERLAY=$overlay"; then fail "the retired $overlay overlay was accepted"; fi
  grep -q 'unexpected manifest member' "$scratch/stderr" || fail "the retired $overlay overlay was not refused by inventory"
  [[ ! -e "$scratch/runner/runtime-publication.json" ]] || fail "the retired $overlay overlay left a receipt"
done
reset_fixture
if verify REINTRODUCE_BOOKKEEPER_DEV=true; then fail 'the retired Bookkeeper development overlay was accepted'; fi
grep -q 'unexpected manifest member' "$scratch/stderr" || fail 'the retired Bookkeeper development overlay was not refused by inventory'
[[ ! -e "$scratch/runner/runtime-publication.json" ]] || fail 'the retired Bookkeeper development overlay left a receipt'
reset_fixture
verify GITHUB_RUN_ATTEMPT=3 PUBLISH_ATTEMPT=3 || fail 'a verification-only retry must accept the original successful publisher attempt'
jq -e '.publicationRunAttempt=="3" and .publisherRunAttempt=="1"' \
  "$scratch/runner/runtime-publication.json" >/dev/null || fail 'retry receipt must bind both workflow attempts'
for publisher_attempt in '' 0 01 2 4; do
  reset_fixture
  if verify GITHUB_RUN_ATTEMPT=3 PUBLISH_ATTEMPT=3 PUBLISHER_RUN_ATTEMPT="$publisher_attempt"; then
    fail 'an invalid or mismatched publisher attempt was accepted'
  fi
  [[ ! -e "$scratch/runner/runtime-publication.json" ]] || fail 'an invalid publisher attempt left a receipt'
done
reset_fixture
if verify TAG_SOURCE=1123456789abcdef0123456789abcdef01234567; then fail 'a moved Git tag with otherwise valid signatures was accepted'; fi
[[ ! -e "$scratch/runner/runtime-publication.json" ]] || fail 'moved Git tag left a receipt'
reset_fixture
verify TAG_KIND=tag || fail 'a matching annotated release tag must verify'
: >"$summary"
for context in VERIFY_FAIL=true PULL_FAIL=true CI_ATTEMPT=3 PUBLISH_ATTEMPT=2 ALTER_MANIFEST=true EXTRA_MEMBER=true \
  EXTRA_NESTED_MEMBER=true EXTRA_DIRECTORY=true \
  MISSING_STORE=true ALTER_STORE=true REINTRODUCE_DISCLOSURE=true \
  MISSING_MIGRATION=true ALTER_MIGRATION=true MISSING_RETENTION=true \
  ALTER_RETENTION=true MISSING_NUMBERS=true ALTER_NUMBERS=true MISSING_CUSTOMER_CHECK=true PAUSE_CUSTOMER_CHECK=true MISSING_CODE_CHECK=true PAUSE_CODE_CHECK=true \
  MISSING_BOOKKEEPER=true ALTER_BOOKKEEPER=true EXTRA_BOOKKEEPER_MEMBER=true \
  VERSION=01.2.3 FOOTER_STAMP=missing FOOTER_STAMP=mismatched FOOTER_STAMP=duplicate \
  RELEASE_DRAFT=true RELEASE_PRERELEASE=true PUBLISHED_AT= \
  WITHDRAW_AFTER_VERIFY=true MOVE_AFTER_VERIFY=true; do
  reset_fixture
  if verify GITHUB_STEP_SUMMARY="$summary" "$context"; then fail 'failed signature/pull, stale attempt or substituted manifests were accepted'; fi
  [[ ! -e "$scratch/runner/runtime-publication.json" ]] || fail 'refusal left a successful publication receipt'
  [[ ! -s "$summary" ]] || fail "refusal left a successful publication summary ($context)"
  if grep -Fqx '## Verified runtime publication' "$scratch/stdout"; then fail "refusal logged a successful publication ($context)"; fi
done
reset_fixture
if verify TAG_KIND=tag TAG_TARGET_KIND=tag; then fail 'an unbounded annotated-tag chain was accepted'; fi
[[ ! -e "$scratch/runner/runtime-publication.json" ]] || fail 'recursive tag left a receipt'
for target in image-signature image-tag manifests-signature manifests-tag; do
  for mutation in '.[0].optional["devantler.source-sha"]="wrong"' \
    '.[0].critical.identity["docker-reference"]="ghcr.io/foreign/site:1.2.3"' \
    '.[0].critical.identity["docker-reference"]="ghcr.io/devantler-tech/business-site:1.2.4"' \
    '.[0].critical.identity["docker-reference"]="ghcr.io/devantler-tech/business-site/manifests:1.2.4"' \
    '.[0].critical.identity["docker-reference"]="ghcr.io/devantler-tech/business-site"' \
    '.[0].critical.identity["docker-reference"]="ghcr.io/devantler-tech/business-site/manifests"' \
    '.[0].optional["devantler.ci-run-attempt"]="1"' \
    '.[0].critical.image["docker-manifest-digest"]="sha256:wrong"' \
    '.[0].critical.image["docker-manifest-digest"]="sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"' \
    '.[0].optional["devantler.manifests-digest"]="sha256:wrong"' \
    '.[0].optional["devantler.manifests-digest"]="sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"'; do
    reset_fixture
    jq "$mutation" "$scratch/$target.json" >"$scratch/changed"
    mv "$scratch/changed" "$scratch/$target.json"
    if verify; then fail 'mismatched signature subject or paired claims were accepted'; fi
    [[ ! -e "$scratch/runner/runtime-publication.json" ]] || fail 'invalid signature left a receipt'
  done
done
# Only this repository's release workflow on this exact tag may have signed the pair: a signature
# from the retired shared publisher, another repository, another workflow file, a branch or another
# tag is refused by the signature check, and never leaves a receipt.
for signer in \
  "devantler-tech/.github/.github/workflows/publish-app.yaml@a76d5df9371cf712a8f60307fde060825a34cf35" \
  "foreign/business-site/$caller@refs/tags/v1.2.3" \
  "devantler-tech/business-site/.github/workflows/ci.yaml@refs/tags/v1.2.3" \
  "devantler-tech/business-site/$caller@refs/heads/main" \
  "devantler-tech/business-site/$caller@refs/tags/v1.2.4"; do
  reset_fixture
  if verify EXPECTED_WORKFLOW="$signer"; then fail "a pair signed by an unaccepted publisher was accepted: $signer"; fi
  grep -q 'refused signature or publication claims' "$scratch/stderr" || fail "an unaccepted signer was not refused by its signature: $signer"
  [[ ! -e "$scratch/runner/runtime-publication.json" ]] || fail 'an unaccepted signer left a receipt'
done
for target in image-signature image-tag manifests-signature manifests-tag; do
  reset_fixture
  jq '.[0].optional["devantler.workflow-ref"]="devantler-tech/.github/.github/workflows/publish-app.yaml@a76d5df9371cf712a8f60307fde060825a34cf35"' \
    "$scratch/$target.json" >"$scratch/changed"
  mv "$scratch/changed" "$scratch/$target.json"
  if verify; then fail 'a signature claiming the retired shared publisher workflow was accepted'; fi
  [[ ! -e "$scratch/runner/runtime-publication.json" ]] || fail 'a shared publisher claim left a receipt'
done
reset_fixture
verify || fail 'the release workflow on its own tag must verify again'
jq -e --arg identity "https://github.com/$workflow" '.publisherIdentity==$identity' "$scratch/runner/runtime-publication.json" >/dev/null ||
  fail 'the receipt does not name this repository'"'"'s release workflow on its tag'
printf 'runtime verification: PASS — origin failure, source immutability, own release workflow on its tag as the only signer, both immutable/tag subjects, paired claims, rendered source closure and current release/tag checkpoints\n'

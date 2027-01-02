#!/usr/bin/env bash
# Exercise the actual framework configuration and generated visitor artifacts.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
scratch="$(mktemp -d)"
trap 'rm -rf "$scratch"' EXIT
unset FEATURE_COMPANY_IDENTITY FEATURE_OFFER_COPY FEATURE_PORTAL_PRIVACY FEATURE_PORTAL_SIGN_UP FEATURE_COACHING_CASE_STUDY FEATURE_INTEGRATION_OFFER_PAGE FEATURE_WEB_APP_OFFER_PAGE FEATURE_WEBSITE_OFFER_PAGE FEATURE_HOSTING_OFFER_PAGE FEATURE_INTEGRATION_EXAMPLE FEATURE_INDEXNOW FEATURE_WORKSHOP_CASE_STUDY \
  FEATURE_PROJECT_PRICE_CLARITY FEATURE_PROJECT_INQUIRY FEATURE_VISITOR_STATISTICS FEATURE_STATISTICS_QUESTION FEATURE_BOOKKEEPER_CASE_STUDY FEATURE_COMPANY_SPONSORSHIP FEATURE_AGENT_PLUGINS_SETUP PUBLIC_CONTENT_PROFILE COMPANY_POSTAL_ADDRESS
bash scripts/build-journal-reference.sh >"$scratch/content.log" 2>&1 || {
  tail -80 "$scratch/content.log" >&2
  exit 1
}
for mode in false published preview hosted independent unset statistics orphan-statistics template; do
  unset FEATURE_COMPANY_IDENTITY FEATURE_OFFER_COPY FEATURE_PORTAL_PRIVACY FEATURE_PORTAL_SIGN_UP FEATURE_COACHING_CASE_STUDY FEATURE_INTEGRATION_OFFER_PAGE FEATURE_WEB_APP_OFFER_PAGE FEATURE_WEBSITE_OFFER_PAGE FEATURE_HOSTING_OFFER_PAGE FEATURE_INTEGRATION_EXAMPLE FEATURE_INDEXNOW FEATURE_WORKSHOP_CASE_STUDY \
    FEATURE_PROJECT_PRICE_CLARITY FEATURE_PROJECT_INQUIRY FEATURE_VISITOR_STATISTICS FEATURE_STATISTICS_QUESTION FEATURE_BOOKKEEPER_CASE_STUDY FEATURE_COMPANY_SPONSORSHIP FEATURE_AGENT_PLUGINS_SETUP PUBLIC_CONTENT_PROFILE COMPANY_POSTAL_ADDRESS
  case "$mode" in
  false) export FEATURE_COMPANY_IDENTITY=false FEATURE_OFFER_COPY=false FEATURE_PROJECT_PRICE_CLARITY=false ;;
  published) export FEATURE_COMPANY_IDENTITY=true FEATURE_OFFER_COPY=false FEATURE_PROJECT_PRICE_CLARITY=true ;;
  preview) export FEATURE_COMPANY_IDENTITY=true FEATURE_OFFER_COPY=true FEATURE_PORTAL_PRIVACY=true FEATURE_COACHING_CASE_STUDY=true FEATURE_PROJECT_PRICE_CLARITY=true ;;
  # The revised offer and its hosting agreement without the portal's privacy text.
  hosted) export FEATURE_COMPANY_IDENTITY=true FEATURE_OFFER_COPY=true FEATURE_COACHING_CASE_STUDY=true FEATURE_PROJECT_PRICE_CLARITY=true ;;
  template) export FEATURE_COMPANY_IDENTITY=true FEATURE_OFFER_COPY=true FEATURE_PORTAL_PRIVACY=true FEATURE_COACHING_CASE_STUDY=true FEATURE_PROJECT_PRICE_CLARITY=true FEATURE_VISITOR_STATISTICS=true FEATURE_STATISTICS_QUESTION=true ;;
  independent) export FEATURE_COMPANY_IDENTITY=false FEATURE_OFFER_COPY=true FEATURE_COACHING_CASE_STUDY=true ;;
  statistics) export FEATURE_COMPANY_IDENTITY=true FEATURE_OFFER_COPY=false FEATURE_PROJECT_PRICE_CLARITY=true FEATURE_VISITOR_STATISTICS=true ;;
  # Statistics never run without the privacy notice that describes them.
  orphan-statistics) export FEATURE_COMPANY_IDENTITY=false FEATURE_OFFER_COPY=false FEATURE_VISITOR_STATISTICS=true FEATURE_STATISTICS_QUESTION=true ;;
  esac
  case "$mode" in
  preview | independent | template) export FEATURE_BOOKKEEPER_CASE_STUDY=true ;;
  false) export FEATURE_BOOKKEEPER_CASE_STUDY=false ;;
  esac
  case "$mode" in
  preview | independent | template) export FEATURE_WORKSHOP_CASE_STUDY=true ;;
  false) export FEATURE_WORKSHOP_CASE_STUDY=false ;;
  esac
  case "$mode" in
  preview | independent | template) export FEATURE_PROJECT_INQUIRY=true ;;
  false) export FEATURE_PROJECT_INQUIRY=false ;;
  esac
  case "$mode" in
  preview | independent | template) export FEATURE_COMPANY_SPONSORSHIP=true ;;
  false) export FEATURE_COMPANY_SPONSORSHIP=false ;;
  esac
  case "$mode" in
  preview | independent | template) export FEATURE_AGENT_PLUGINS_SETUP=true ;;
  false | published) export FEATURE_AGENT_PLUGINS_SETUP=false ;;
  esac
  case "$mode" in
  preview | hosted | independent | template) export FEATURE_INTEGRATION_OFFER_PAGE=true FEATURE_WEB_APP_OFFER_PAGE=true FEATURE_WEBSITE_OFFER_PAGE=true FEATURE_INDEXNOW=true ;;
  published) export FEATURE_INTEGRATION_OFFER_PAGE=false FEATURE_WEB_APP_OFFER_PAGE=false FEATURE_WEBSITE_OFFER_PAGE=false FEATURE_INDEXNOW=false ;;
  esac
  # The hosted mode proves that the hosting page, the integration example and their links stay away while every other offer page is there.
  case "$mode" in
  preview | independent | template) export FEATURE_HOSTING_OFFER_PAGE=true FEATURE_INTEGRATION_EXAMPLE=true ;;
  published | hosted) export FEATURE_HOSTING_OFFER_PAGE=false FEATURE_INTEGRATION_EXAMPLE=false ;;
  esac
  export COMPANY_POSTAL_ADDRESS=$'Example & <b>company-address-fixture-187</b> 1\n1234 Exampletown'
  if [[ "$mode" == template ]]; then
    export PUBLIC_CONTENT_PROFILE=production-template
    # Include every scheduled route and translation, even before its publication day.
    last="$(node scripts/scheduled-site.mjs moments | tail -1)"
    if [[ -n "$last" ]]; then
      export PUBLIC_SITE_AT="$last"
      bash scripts/build-journal-reference.sh
    fi
  fi
  if ! npm --prefix web run build >"$scratch/svelte-$mode.log" 2>&1; then
    tail -80 "$scratch/svelte-$mode.log" >&2
    exit 1
  fi
  node web/tests/check-company-output.mjs
  node web/tests/check-output.mjs enabled
  node web/tests/check-projects-output.mjs enabled
  node web/tests/check-discovery-output.mjs enabled
  if [[ "$mode" == published ]]; then node web/tests/company-output-controls.mjs; fi
  if [[ "$mode" == hosted ]]; then node web/tests/company-output-controls.mjs agreement; fi
  node scripts/check-customer-scope.mjs web/build true
  node scripts/check-offer-rollout.mjs web/build
  node web/tests/check-statistics-output.mjs
  if [[ "$mode" == template ]]; then
    node scripts/check-accessibility.mjs public web/build
    node web/tests/check-statistics-consent-browser.mjs
  fi
  printf 'Actual Svelte company configuration: %s PASS\n' "$mode"
done

# Native framework validation must reject ambiguous switches before output.
unset COMPANY_POSTAL_ADDRESS PUBLIC_CONTENT_PROFILE FEATURE_COMPANY_IDENTITY FEATURE_OFFER_COPY FEATURE_PORTAL_PRIVACY FEATURE_PORTAL_SIGN_UP \
  FEATURE_COACHING_CASE_STUDY FEATURE_PROJECT_PRICE_CLARITY FEATURE_PROJECT_INQUIRY FEATURE_VISITOR_STATISTICS FEATURE_STATISTICS_QUESTION FEATURE_BOOKKEEPER_CASE_STUDY FEATURE_INTEGRATION_OFFER_PAGE FEATURE_WEB_APP_OFFER_PAGE FEATURE_WEBSITE_OFFER_PAGE FEATURE_HOSTING_OFFER_PAGE FEATURE_INTEGRATION_EXAMPLE FEATURE_INDEXNOW FEATURE_WORKSHOP_CASE_STUDY FEATURE_COMPANY_SPONSORSHIP FEATURE_AGENT_PLUGINS_SETUP
for flag in FEATURE_COMPANY_IDENTITY FEATURE_OFFER_COPY FEATURE_PORTAL_PRIVACY FEATURE_PORTAL_SIGN_UP FEATURE_COACHING_CASE_STUDY FEATURE_PROJECT_PRICE_CLARITY FEATURE_PROJECT_INQUIRY FEATURE_VISITOR_STATISTICS FEATURE_STATISTICS_QUESTION FEATURE_BOOKKEEPER_CASE_STUDY FEATURE_INTEGRATION_OFFER_PAGE FEATURE_WEB_APP_OFFER_PAGE FEATURE_WEBSITE_OFFER_PAGE FEATURE_HOSTING_OFFER_PAGE FEATURE_INTEGRATION_EXAMPLE FEATURE_INDEXNOW FEATURE_WORKSHOP_CASE_STUDY FEATURE_COMPANY_SPONSORSHIP FEATURE_AGENT_PLUGINS_SETUP; do
  if env "$flag=ambiguous" npm --prefix web run build >"$scratch/rejected.log" 2>&1; then
    printf 'Invalid business setting was accepted: %s\n' "$flag" >&2
    exit 1
  fi
  grep -q 'true or false' "$scratch/rejected.log"
done
export FEATURE_COMPANY_IDENTITY=true
for address in '' 'company-address-fixture-187' $'company-address-fixture-187\t1\n1234 Exampletown'; do
  if COMPANY_POSTAL_ADDRESS="$address" npm --prefix web run build >"$scratch/rejected.log" 2>&1; then
    printf 'Incomplete company address was accepted\n' >&2
    exit 1
  fi
  grep -q COMPANY_POSTAL_ADDRESS "$scratch/rejected.log"
  if grep -q company-address-fixture-187 "$scratch/rejected.log"; then
    printf 'Address leaked into diagnostics\n' >&2
    exit 1
  fi
done
if PUBLIC_CONTENT_PROFILE=invalid npm --prefix web run build >"$scratch/rejected.log" 2>&1; then
  printf 'Unknown content profile was accepted\n' >&2
  exit 1
fi
grep -q 'PUBLIC_CONTENT_PROFILE must be' "$scratch/rejected.log"
# With identity off the public application needs no private disclosure input.
unset FEATURE_COMPANY_IDENTITY FEATURE_OFFER_COPY FEATURE_PORTAL_PRIVACY FEATURE_PORTAL_SIGN_UP FEATURE_COACHING_CASE_STUDY FEATURE_INTEGRATION_OFFER_PAGE FEATURE_WEB_APP_OFFER_PAGE FEATURE_WEBSITE_OFFER_PAGE FEATURE_HOSTING_OFFER_PAGE FEATURE_INTEGRATION_EXAMPLE FEATURE_INDEXNOW FEATURE_WORKSHOP_CASE_STUDY \
  FEATURE_PROJECT_PRICE_CLARITY FEATURE_PROJECT_INQUIRY FEATURE_VISITOR_STATISTICS FEATURE_STATISTICS_QUESTION FEATURE_BOOKKEEPER_CASE_STUDY FEATURE_COMPANY_SPONSORSHIP FEATURE_AGENT_PLUGINS_SETUP COMPANY_POSTAL_ADDRESS PUBLIC_CONTENT_PROFILE
npm --prefix web run build >"$scratch/default.log" 2>&1
node web/tests/check-output.mjs enabled
node web/tests/check-projects-output.mjs enabled
node web/tests/check-discovery-output.mjs enabled
printf 'Native invalid-config, private-diagnostic and identity-off controls: PASS\n'

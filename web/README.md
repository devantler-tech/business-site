# Svelte public frontend

SvelteKit and Svelte render the complete public site. The backend remains Go under
[server/](../server/README.md); the runtime serves this static public output.
Every local build and runtime package uses Svelte. The frontend release gate and Astro
application/compiler are retired by [ADR 0027](../docs/adr/0027-svelte-only-public-build.md).

## Develop and build

Use the Node 26 version in [`.node-version`](../.node-version), npm 11, Bash and a
complete Git checkout. From the repository root:

```sh
npm ci
npm --prefix web ci
npm run dev -- --host 127.0.0.1
LC_ALL=C npm run build
npm run preview -- --host 127.0.0.1
```

Stop local servers with Ctrl+C. The normal build writes canonical `dist/`; the Svelte adapter
writes `web/build/`. Neither command publishes. Before a standalone `web/` build, run
`bash scripts/build-journal-reference.sh`. Regenerate content and restart development after
changing authored Markdown or shared content inputs. Never edit generated output.

## Content and routes

The public application retains English/Danish Home, About and Projects, all English Journal
articles, three main archive pages, complete topic/author archives,
RSS, CV/thesis downloads, sitemap, robots, sharing images and the Devantler Tech logo favicon.
Historical project redirects and the retired-guide redirects in `src/retired-guides.ts` preserve
heading fragments and native continuation links. Do not invent Danish articles or feeds.

The maintained content remains under `src/content/docs/`. `src/data/build-content.mjs`
compiles Markdown with Satteri, YAML metadata and Expressive Code, resolves local images with
Sharp, and renders the CV from `src/data/cv.ts` with the existing PDFKit layout/font packages.
The template index derives cards from the maintained Markdown collection. Legacy catalogue/CV
metadata still serves cross-product drift checks.

Ignored `.generated/` records bind full bodies, heading IDs, copy payloads, tables, adjacent
navigation, metadata, committed dates, RSS and assets to the actual source fingerprint. Capture
and readback reject changed inputs, incomplete inventories and missing/altered dependencies.
The compiler uses inspected regular files. Local Mermaid modules load only for diagram articles;
accessible text remains available without JavaScript. Ordinary code uses a separate copy controller.
The retained `/_astro/` image namespace preserves public URLs without an Astro dependency.

The adapter owns canonical sitemap membership and excludes redirects/noindex pages. The promoter
checks the independent complete route inventory, resource closure, visitor privacy, private-output
refusals and this build's nonce/full file hashes before replacing `dist/`. It adds no CNAME and
refuses a CNAME or copied publication receipt. A failed build removes publishable-looking output.

## Independent business settings

`web/src/env.ts` declares server-only build settings. `FEATURE_COMPANY_IDENTITY` and
`FEATURE_OFFER_COPY` independently default to false and reject ambiguous values. Identity enables
the footer, email and two company disclosures. Its validated address appears only in those two
HTML documents; shared data, scripts and unrelated routes must never carry it. Local fixtures use
fictional addresses. `PUBLIC_CONTENT_PROFILE=production-template` retains the existing Go runtime's
escaped address placeholders. Invalid profiles fail. Revised-offer copy is separately gated; the
production-template package enables it.

`FEATURE_COACHING_CASE_STUDY=true` previews the bilingual coaching example and its email inquiry
links when company identity is enabled. The production-template package enables the case study.
The default package keeps it hidden.

`FEATURE_PROJECT_INQUIRY=true` previews a localized starter email and the visible company address
on the homepage when company identity is enabled. It also uses the case name in the Danish coaching
inquiry subject. Both packaged profiles keep it off.

`FEATURE_BOOKKEEPER_CASE_STUDY=true` shows the bilingual Bookkeeper case and its email inquiry
links when company identity is enabled. The production-template package enables it.

`FEATURE_WORKSHOP_CASE_STUDY=true` shows the bilingual web-app case and fictional workshop
demo when company identity is enabled. The demo keeps the response in the page and creates
the sample CSV in the browser. The production-template package enables the case.

`FEATURE_PROJECT_PRICE_CLARITY=true` previews the bilingual pricing labels and explains which
one-time price applies when a project is ordered without hosting. The production-template
package enables the clarification. The default package keeps it off.

`FEATURE_INTEGRATION_OFFER_PAGE=true` adds `/integrations/` and `/da/integrations/` to a local
build with company identity enabled. The pages show the price and scope of the homepage's web service card,
and link to the Bookkeeper example when its case is available. The production-template package enables the offer.

`FEATURE_INTEGRATION_EXAMPLE=true` adds `/integrations/example/` and `/da/integrations/example/`, a made-up connection
to try, when the integrations page is there too. The production-template package enables it.

`FEATURE_WEB_APP_OFFER_PAGE=true` adds `/web-apps/` and `/da/web-apps/` to a local build with
company identity enabled. The homepage web-app card links to the page, and the workshop case links
to the card. The production-template package enables the offer.

`FEATURE_WEBSITE_OFFER_PAGE=true` adds `/websites/` and `/da/websites/` to a local build with company
identity and `FEATURE_OFFER_COPY` enabled. Its price, scope and answers are the homepage's own, and the
footer of every page links to it. The production-template package enables the offer. From `websiteCheckFrom` in
`src/data/schedule.mjs` the page also offers a free website check, and `/website-check/` and
`/da/website-check/` describe it. From `coachPageFrom`, with `FEATURE_COACHING_CASE_STUDY` enabled too,
`/websites/coaches-and-therapists/` and `/da/websites/coaches-and-therapists/` show what a coach needs, with a real website.

`FEATURE_HOSTING_OFFER_PAGE=true` adds `/hosting/` and `/da/hosting/` when the website page is there too. They tell an owner
how to move an existing website, web app or integration here, with the homepage's own monthly prices. The menu, the
homepage and the two posts about changing supplier link to them. Every package keeps the page off until the prices and
terms are approved and we have tried a move ourselves (#2243).

`FEATURE_PORTAL_SIGN_UP=true` shows visitors that they can create a portal account themselves: a link on the
home page and the matching text in the privacy notice. Every package keeps it off. It belongs to the portal's own
`PORTAL_SIGN_UP_FLAG`, and only the maintainer opens sign-up (#904). To open it, release the
website with this setting and that day as the date of the privacy notice, then switch the portal on right after, so
the notice is public before anybody signs up. To close it, switch the portal off, which ends sign-up at once, and
release the website without the setting right after.

`FEATURE_STATISTICS_QUESTION=true` lets pages ask about visitor statistics after one screen of
scrolling, when company identity and `FEATURE_VISITOR_STATISTICS` are enabled. Only the production package
enables it.

`FEATURE_INDEXNOW=true` publishes the public ownership file that search engines read before they accept
an [IndexNow](https://www.indexnow.org/documentation) update notice. The production-template package
publishes it; other packages do not. Publishing the file sends nothing. After an approved page has
changed and is live, check it with `node scripts/submit-indexnow.mjs <page address>`, then add
`--submit` before the address to send one notice. Do not send pages that have not changed since the
file went live.

The approved VAT-inclusive guide prices, public/private customer invitation, six-tool catalogue
and bilingual content are permanent. The old frontend variable has no effect. Unsupported old
preview/client/featured presentation combinations fail rather than silently changing the result.
None of these settings activates Go portal sign-in, customer intake, country eligibility or payments.

## Verification and publication

```sh
LC_ALL=C bash scripts/check-svelte-frontend.sh
bash scripts/journal-history.test.sh
node --test scripts/public-build.test.mjs scripts/public-build-contract.test.mjs
```

The frontend check audits dependencies, runs native unit/type checks, validates source-bound
content, all visitor routes and negative controls, then exercises independent company/offer states,
invalid settings and private-diagnostic/address confinement. The history test uses real commits,
actual workflow checkout depths and shallow/incomplete-history refusals. Native Markdown tests
cover complete tables/bookmarks/copying/diagrams and rejection of executable content.

The runtime release admits only an original successful main CI build behind the enabled
`RUNTIME_PUBLICATION_ENABLED` switch; GitHub Pages publication is retired. There is one public
frontend. Signed immutable images and Git revisions remain recovery evidence. A merge/build is
not live proof: verify the runtime release, its publication receipt and the visitor journeys.

After the production rollout, use the immutable application image from the verified publication
receipt to check both homepages, the six English and Danish service enquiries and their share previews. Run this
from the repository root with the existing read-only Platform access and the root dependencies installed
with `npm ci`.

```sh
node web/tests/check-live-service-enquiries.mjs "$expected_image"
```

Exit 2 leaves verification pending until the expected image is serving on every replica. Exit 1
identifies an unusable page, enquiry link, indexing directive or share preview. The probe checks the
public sitemap, canonical URLs and language alternates using public GET requests. It checks that the
two homepages declare the same site name and root URL, with their own canonical URLs. Each service
page must have its localized share title, canonical share URL and a same-origin JPEG that loads.

To run the public checks from GitHub Actions, dispatch **Live Mobile Pricing** from `main`
with `journey=service-enquiries` and `expected_version` from the signed publication, for example
`v3.185.0`. The runner checks the version on both homepages and all six offers and fetches each
share JPEG. Confirm the publication's immutable image is serving on every replica before dispatch
and after the check completes.

For the browser check after a rollout, dispatch **Live Mobile Pricing** from `main` with
`journey=service-offers` and `expected_version` set to the published version. The check follows each
web-app offer to Projects and confirms that the workshop demo reopens after a visitor closes it.

With Go 1.27.5, `bash scripts/package-runtime.sh --release` creates `runtime-dist/`;
`--production-template` creates `runtime-production-dist/`. Both use Svelte and ignore ambient
presentation inputs. The optional historical `--svelte` argument is a compatibility alias.
CI tests each package, extracted archive and restricted container. Packaging does not deploy.

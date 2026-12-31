# Business-site contributor reference

This directory holds contributor documentation and architecture decisions, not the Svelte
application or authored reading content. Start with the [project README](../README.md) for
local first use and [CONTRIBUTING.md](../CONTRIBUTING.md) for the complete contribution path.
The reference below covers editorial standards, bilingual content, catalogue maintenance,
CV data and build-time previews. Application paths are relative to the repository root.

The devantler-tech platform serves devantler.tech from this repository's signed Go runtime.
CI builds the production image for each commit on `main`. The release selects the tested image,
and `publish-runtime.yaml` hands it to the platform. The same runtime serves the customer portal.

Use the [new service checklist](new-service-checklist.md) when deciding whether to offer another
kind of software.

## When a release gets stuck

**Before enabling automatic releases**, review everything since the last stable version.
Keep changes that must wait behind a switch that is off or in a pull request labelled
`blocked`. Check the manual dry run below. The source policy in `.github/runtime-publication`
must say `enabled` and the repository variable `RUNTIME_PUBLICATION_ENABLED` must be `true`.
Then set `RUNTIME_AUTO_RELEASE_ENABLED=true` under Settings → Secrets and variables → Actions
→ Variables. Leaving it unset or setting it to `false` keeps starts manual.

**To reserve production**, use the [production reservation](https://github.com/devantler-tech/platform/issues/9008).
Scheduled releases defer when the issue is open or unreadable, including at the final handoff.
Let queued and running releases finish before starting maintenance.

**To pause the website schedule separately**, set `RUNTIME_RELEASE_PAUSED=true`. Set it to `false`
or remove it to resume. Leave the publication switch enabled so that existing tags can finish.
No new push is needed. The schedule checks every ten minutes. GitHub can delay or miss a check.

- **No new version.** Look at the latest `auto-release-runtime.yaml` run. It waits during the
  backup from 03:00 until 05:30 Copenhagen time, including in summer. If GitHub delays an
  automatic release into that window, the release job checks again before creating a tag
  and leaves the work for the next check after backup. It also waits for the
  newest commit on `main` to pass push CI. Check for a failed or cancelled run and fix the
  cause. The next good commit can ship. A long pause can outlast the 90-day CI archive.
  If the run can no longer be retried, let the next push produce fresh evidence.
- **The queue run changed.** Before choosing reuse, main falls back to full testing on
  any mismatch. If evidence changes after that choice, publication stops. Use **Re-run all
  jobs** to test the commit on main. A publisher retry rechecks the selected archives.
- **An admitted run without a release.** The release job uses the admitted commit even
  when main advances. A missing published version fails the result check. The next
  eligible start checks the unreleased range, time and CI again. If a tag exists,
  check the GitHub release and publication receipt before taking manual action.
- **The site is unchanged after 15 minutes.** Check the publication receipt in
  `publish-runtime.yaml`. If publication failed, inspect the failed job before retrying it.
  With a good receipt, check delivery on the platform. Avoid creating another release.
- **The signed-in portal check failed.** The published version is already out. The reporter
  checks every 20 minutes and updates one issue, **Signed-in portal check failed**, with
  the version and run. Retry only the failed portal jobs. You can also use
  `gh workflow run check-signed-in-portal.yaml --ref main -f version=3.133.6` to repeat
  just the walk, replacing the example version. Close the issue after a good check.
  For a timeout with no test failure, retry without changing code (#1705).
- **The database migration fails.** Follow
  [the recovery steps](../deploy/README.md#recovery-after-an-additive-migration).

### Release by hand

This works with automatic starts off or paused. A real request during backup waits until
05:30. Check the latest `main` push CI, then run the first command. Continue only if the log
says “The next release version is …”. Set `source` to the full signed commit from that run
before the second command. If `main` moves, start again with the newer commit.

```sh
gh workflow run release-runtime.yaml --ref main -f mode=dry-run
gh workflow run release-runtime.yaml --ref main -f mode=release -f expected_source="$source"
```

For an urgent rollback, title the pull request and commit `revert: …` and release by hand.
Leave a released migration in place. The same manual path can ship a privacy notice
(`docs(privacy)`) without waiting for another feature or fix. Follow the
[rollout checks](../AGENTS.md#maintenance) for every version.

## Develop

```sh
# From the repository root
npm ci
npm --prefix web ci
npm run dev -- --host 127.0.0.1  # stop with Ctrl+C
LC_ALL=C npm run build          # production build and visitor checks
```

Use Node 26.15.1 or later in the Node 26 line and npm 11. Workflows install the exact
version pinned in [`.node-version`](../.node-version). The runtime packager and package
engine ranges use the pin as the minimum release within that major. The frontend's Node
type definitions follow the major version.
CI clean-installs with npm 11.4.2 before repeating the install with the runner's current
npm 11. Older supported npm versions require a nested optional Markdown peer that
newer npm releases can omit when generating a lockfile. For intentional dependency
changes, regenerate the lockfile with the compatibility version:

```sh
npx --yes --package=npm@11.4.2 npm install --package-lock-only --ignore-scripts
```

Then run `npx --yes --package=npm@11.4.2 npm ci --ignore-scripts`, ordinary `npm ci` and the build
from the repository root. A newer generator's output is acceptable only when it passes the same
clean-install checks. These commands change local dependencies/lockfile, not the published site.

## Business website

The Svelte routes under `web/src/routes/` render the English/Danish business pages.
Offer amounts and translated copy live in `src/components/business/business-copy.ts`;
quality copy lives in `client-copy.ts`. Native server-only settings in `web/src/env.ts`
control company identity and revised offer copy independently. Projects uses `client-products.ts`,
`portfolio-content.ts` and the complete dated ranking snapshot. Every build retains the six-tool
catalogue, public website example, historical links and bookmarks. See `web/README.md`.
Prices are introductory guides, not an automatic checkout:
project scope, hosting capacity, external fees and support are agreed in a written proposal.
Both homepages advertise project planning from January 2027. The separate “Other requests”
option invites enquiries outside the three priced services through the existing contact section.
Each request is assessed for fit before scope, timing and price are agreed; it has no fixed
starting or monthly price and does not create or accept a private portal order.
The app guide covers a focused first version, not a ceiling on application size. Larger builds
use separately agreed iterations with their own scope, schedule and price. Monthly quotes are
rounded totals based on hosting costs plus a fixed service fee to Nikolai, with amounts and
changes agreed before work begins; the site does not invent a fee amount or rounding increment.

`FEATURE_OFFER_COPY=true` selects the hosting and Pace model from #814 and #891, which the
production-template package publishes. The initial project still goes through a quote.
Fixed-price hosting includes bug fixes, security updates and routine maintenance. Optional
Slow Pace, Medium Pace and Fast Pace subscriptions provide different amounts of capacity for
ongoing feature development, which starts and costs money only after the initial project is complete. Customers approve any increase to their hosting price before work
or charging starts. Pace prices are VAT-inclusive; Pace hours are never published.

Home, About and Projects use the previous English and Danish copy when the flag is false or
unset, as in the default package. CI checks all six routes with the flag enabled, disabled and
unset. Live verification and removal of the temporary flag are tracked in #18 and #891.

The VAT-inclusive fixed prices the maintainer approved on 15 November 2026 are DKK 6,000 plus
300/month for a website, 15,000 plus 800/month for a web app and 9,500 plus 500/month for an
integration, with no hourly rates. Each price is marked "incl. VAT" / "inkl. moms" and the note
states the included 25% Danish VAT. The launch offer takes 25% off the one-time price for the first
50 customers who order with hosting. The totals live in `vatInclusiveOffers` and `launchDiscount`
in `business-copy.ts`; `scripts/vat-prices.test.mjs` guards the exact approved totals, launch
prices and net floors. Current ordinary company facts
are shared by the public frontend and every package profile. The temporary VAT gate and historical
comparison inputs are removed in source. Reviewed publication and fresh bilingual live verification
remain tracked in #346 until their completion is recorded.
The production-template packager enables company identity and the revised offer. The customer
invitation is permanent. Every package retains current prices. This does not activate orders,
payments or additional customer eligibility.

The site keeps the original green palette and locally served Matrix artwork. Its appearance
selector offers System, Light and Dark in both languages. The small head script applies the saved
choice before painting, follows system changes in System mode, and retains the existing
`starlight-theme` preference with supporting pages. If browser storage is blocked, switching still
works for the current page. Without JavaScript, the page follows the system theme and hides the
inactive selector. `scripts/theme.test.mjs` tests the actual controller in CI.

The introduction identifies Nikolai with the existing public `profile.jpg` photograph, biography
and GitHub links. First-person English/Danish copy explains the independent business without
inventing client endorsements; the featured business presentation omits personal/family framing. The real photograph
also supplies the sharing image. Built-page checks verify the portrait and profile journey.

Selected work uses the same Svelte visitor presentation on Home and Projects in both languages.
AS - Coaching, vaner og ro includes a real public homepage capture, a compact responsive thumbnail
linked to its original local JPEG in a new tab, and a separate link to the public website.
Built-page checks verify the website example, its thumbnail, the readable full capture and the
localized visit action.

Home opens with a short film beside the headline: a made-up bakery asks for a website, accepts a fixed price, follows
the work in the client portal and opens the finished site. The three steps further down say the same in words. There is
a wide version for computers and a tall one for phones, in each language (`web/src/lib/FilmStage.svelte`, `film.js`).
It stands still on its first picture until somebody starts it, and only then loads. It has no sound, can be paused, stops
out of view and ends on the picture it started with. The portrait lies over one corner and makes room while it plays.
Where two columns don't fit, the film stands between the headline and the description. Without JavaScript the browser's
own controls stay.
Home then puts plain-language quality and security highlights before prices and one compact public website example.
Projects leads with selected work, followed by up to six curated, maintained public tools.
Home states that optional hosting runs in the EU on Hetzner servers, scoped to where the project runs;
domains, email, backups and other connected services can use other providers and locations.
Home avoids source-code links; Projects offers controlled public project destinations
and wider-work navigation, not raw code files or workflows. The journal and existing technical documentation retain their own detail. The copy
describes verified practices rather than universal coverage, certification, vulnerability-free
software or unlimited maintenance. Project-specific checks and ongoing support remain scoped.

### Featured portfolio (#5)

The English and Danish Home and Projects pages show the public AS - Coaching, vaner og ro website as a
compact example. The original technical inventory and historical bookmarks remain available.
The wider public-work link leads to the organization.

Projects selects up to six curated maintained tools from complete public GitHub metadata,
ordered by descending stars and repository-name ties. A smaller curated set is published without
filler; a read that leaves fewer than three eligible tools aborts publication. Games, templates,
shared repository automation (`.github`), forks, archived and private repositories cannot enter
this showcase. All twelve entries remain in the
underlying inventory. KSail and Agent Plugins are labelled source-available with their PolyForm Shield
terms, not unrestricted open source. Stars indicate popularity, not a quality guarantee.

The production runtime package refreshes the complete metadata before its build with read-only
GitHub authority; no GitHub API call or token is sent to a visitor's browser. Stars only decide which tools
the page shows and in what order; the page itself shows no numbers. Failed, partial or malformed reads abort
the package and leave the live runtime as it was; they are never presented as a fresh read.
CI refreshes the ranking each time it builds the production image, and a runtime release serves
the image built from its `main` revision. There is no separate daily refresh.
Every build verifies the emitted English and Danish pages, including rankings, prices, inquiry,
appearance, historical bookmarks and images.

The same Svelte shell serves Home, About, Projects, the English Journal and the Danish versions of its posts for buyers.
All main, topic and author archives remain local; the main archive has five-post pagination,
and filtered archives contain every matching post. Each native card title remains the single
keyboard destination. The shared card controller leaves nested controls and reading surfaces alone.

The native content builder reads all authored articles, preserves complete prose,
heading bookmarks, copy payloads, tables, diagrams, committed dates and metadata, and generates
RSS plus its image closure. Source fingerprints and digests bind generated input to the actual
checkout. Svelte emits the sole public application. Run `scripts/build-journal-reference.sh`
before standalone frontend builds; `npm run build` prepares it automatically. The retained
`/_astro/` image URLs are compatibility paths without an Astro compiler or runtime.

Projects presents selected work first: a public website, a web app with a working demo and an integration.
Each has a picture (`web/src/lib/ServiceVisual.svelte`) and leads to the page about that service. Then follow
KSail with its real desktop capture, where private details are masked, and up to five more maintained tools.
Earlier studies are not shown there; the thesis stays available from the CV.
The main menu and the footer list the three service pages and the prices (`service-navigation.ts`), and a bar on each
service page leads to the other two. Both menus use the browser's own popover, so they work without a script.
The legacy active/completed URLs redirect to the public tools on `/projects/`. The
documentation sidebar links only to that canonical page. Browser redirects preserve incoming
heading fragments, which land on the corresponding public tool or website example.
The site has no technical guides (#697). Each former guide address in `web/src/retired-guides.ts`
is a `noindex` redirect that preserves heading bookmarks: the template guides, including the old
`/templates/gitops-tenant-template/`, forward to the template's GitHub README, `/templates/` to the
public tools on Projects, and `/agentic-engineering/` to the Journal post that carries the process
diagram. Their canonical/noindex metadata, fallback section, no-JavaScript continuation and absence
from the sitemap are checked against actual build output.
The deployed-platform bookmark lands on the separate Platform hosting-project example, not the
reusable Platform Template in the public software catalogue. The explicit legacy rollback opens
a bookmarked card's containing disclosure when one exists. Links without a fragment and the no-JavaScript
fallback use the relevant section. Root horizontal overflow is
clipped without creating a non-scrolling ancestor
that would break the documentation header's sticky positioning.

Journal covers and project illustrations use the green/charcoal workshop series in
`src/assets/editorial/`. [Asset provenance](../src/assets/PROVENANCE.md) distinguishes generated
illustrations from the real portrait, product captures and authored diagrams; the complete prompts
are recorded alongside the assets. Every post has its own topic-specific cover, and unrelated
site subjects do not share those covers. Translations, responsive sizes and repeated views of
the same subject may use its same image. Source and emitted-image checks reject duplicated
paths or decoded pixels. Covers do not replace factual inline screenshots or diagrams.

`npm run build` renders the business experience directly and verifies its English/Danish visitor
journeys and supporting pages. The same command is used by CI and the runtime packager.
The core business pages are always rendered. Short-lived presentation flags protect reviewable
redesigns; reverting the publication change and redeploying remains the recovery path.

Business copy describes websites, web apps and services without size-based marketing qualifiers.
Starting prices cover an agreed first version, not a ceiling on eventual application size; further
development is scoped and quoted separately. This neutral wording is shared by published, preview
and rollback presentations. Keep current registration wording consistent across maintained journeys; historical technical
writing retains its own context. The generated Home, About and Projects checks cover both languages and
sharing metadata. The offer-release check distinguishes actual maintenance terms, not app labels
or inquiry wording; the separate revised-hosting activation in #18 is unchanged.

The public customer invitation covers private customers and businesses in Denmark and the rest
of the EU. Scope, price and applicable VAT are confirmed before an agreement. Projects outside
the EU need a separate eligibility assessment before an offer; this is not automatic worldwide
availability. `customer-scope.ts` supplies this boundary to the Svelte
candidate independently of offer and identity release flags. Following verified source-owned
publication and English/Danish live visits, the invitation is permanent in ordinary, explicitly
false and entirely unset builds. The temporary customer-scope release setting has been removed
from both frontends, publication and packaging. Every build checks all six English/Danish
Home, About and Projects routes, including emitted metadata and deliberate output mutations.
This copy is not order authorization: tax confirmations remain under #147,
server-side eligibility under #146, and the separate hosted-offer assessment under #18.

`src/data/company.json` holds the maintainer-confirmed registered name, CVR, ordinary sole-proprietor
type, VAT effective date, owner and business email. These current facts apply to every price
state. With the default-off `FEATURE_COMPANY_IDENTITY=true` release preview,
the shared footer identifies Devantler Tech (CVR 46830385), and Home offers a direct email
link to `ned@devantler.tech` with LinkedIn as an alternative. False and entirely unset builds
retain the existing LinkedIn contact and footer until reviewed activation and live proof.
The email link opens the visitor's email application; the site does not send messages itself.
The maintainer has confirmed receipt at the business email. Required company-address
disclosure and deployed English/Danish proof remain under
[#3917](https://github.com/devantler-tech/monorepo/issues/3917) and the legal audit in #19.
The supplied registered address is also private: publish it on the website only where legally
required, and never duplicate it in public backlog evidence. The English/Danish company-information
pages group the registered facts and physical address behind native footer links. The address is
rendered as escaped text only on those pages and excluded from the site's search index. Publication
does not make the address confidential: it will be visible on the public disclosure page.

The production-template packager enables `FEATURE_COMPANY_IDENTITY` without the address: the two
company pages carry escaped placeholders, and the runtime fills them at start from its private
projected disclosure file. A missing or unsafe file stops the runtime before it serves. A
default-profile build with identity enabled instead reads the two-line `COMPANY_POSTAL_ADDRESS`
and aborts if it is missing, empty, malformed or contains control characters. Both inputs are
server-only configuration, not browser environment variables; the required address still appears
in the two public HTML pages. CI uses a fictional fixture, never the registered residential address.
For a local preview, provide an explicitly fictional two-line `COMPANY_POSTAL_ADDRESS` together
with `FEATURE_COMPANY_IDENTITY=true`. Explicit-false and entirely-unset builds require no address,
omit disclosure links and redirect the company routes to their localized homepage. The generated
disclosure checks run in every build. This resolves only the identification/contact portion of #19;
it does not establish blanket Danish-law compliance or activate the revised offer, portal orders,
authentication, agreements, payments or subscriptions. The wider audit remains open.
There is no contact-form backend, automatic booking,
payment flow or paid product subscription. Home, About and Projects are translated; the journal,
CV and detailed technical documentation remain in English and are labelled accordingly.

## Visitor statistics and browser storage

The separate Go module in `server/` provides default-off invitation-only browser
sign-in through one identity broker, with durable private sessions and current
client/operator authorization. It is not included in the static public artifact,
and the runtime keeps it off with no production provider wiring. See its [runtime boundary and
validation guide](../server/README.md); deploying and enabling the real portal
requires the remaining provider, operational and legal release gates.

Both the business layout and supporting Journal/documentation layout serve their scripts locally.
Every production build checks all emitted HTML for automatic external scripts and statistics
attributes against the rules for its selected profile. Links to other websites remain ordinary links;
public repository metadata is refreshed by the runtime packager, not by visitors' browsers.

Use Cloudflare's edge traffic totals for basic counts. The public HTML responses prevent Cloudflare
from injecting its Web Analytics browser script. Label HTTP request totals as requests because
they can include assets and automated traffic. Extended website statistics through the
platform's self-hosted Umami run only after a visitor says yes.
`scripts/package-runtime.sh` enables the default-off `FEATURE_VISITOR_STATISTICS`
only in the production template (`scripts/package-profile-contract.test.mjs`). Statistics run only with
`FEATURE_COMPANY_IDENTITY`, whose privacy notice describes them.

With statistics enabled, every business-layout page loads one local controller,
`src/components/business/statistics-consent.js`, which sends nothing itself. The reviewed tracker
element (`src/components/business/visitor-statistics.ts`: devantler.tech only, Do Not Track honoured,
no query strings or fragments) waits inert in a `<template data-statistics-tracker>`; the controller
copies it into the page only after a yes. The footer opens a panel with equal Yes and No buttons,
and the privacy notice includes the same choices.

The default-off `FEATURE_STATISTICS_QUESTION` also asks a visitor who has not answered, one screen
down so that the panel never covers the first contact button; closing it then counts as a no. It is
not shown when the browser sends Do Not Track or storage is blocked. The same flag switches the
privacy notice to the text that describes this. `scripts/package-runtime.sh` enables it only in the
production template.

The only value this controller stores is `devantler-statistics-consent` in `localStorage`: the answer
and its date, expiring after 12 months.
The tracker rechecks consent before each event. Saving a withdrawal reloads the page when the
tracker was running. If the browser rejects the save, the controller stops sending on the current
page and tries to clear the old answer. If that also fails, the tab can remember the refusal until
it can replace the old answer. Contact and sign-in links carry the click events named in
`visitor-statistics.ts`; they are plain links, and the tracker sends their events only after a yes.

`scripts/visitor-privacy.mjs` admits exactly that tracker, only inside its template, and those events,
and only in a released build; it also inspects template content. `web/tests/check-statistics-output.mjs`
and the `statistics` modes of `scripts/check-svelte-company.sh` check the built pages both ways.
`web/tests/visitor-statistics.test.ts` runs the controller against a minimal page, and
`web/tests/check-statistics-consent-browser.mjs` checks a built statistics page in Chromium with
the question released: asking after one screen, no tracker request before a yes, a yes loads the tracker, and a no and a withdrawal
stop it. The settings panel opens and closes by keyboard and its answers look the same. That check needs Playwright, which the site does not
install: set `PLAYWRIGHT_MODULE` (and `PLAYWRIGHT_CHROMIUM` if its own browser is missing).

The Umami deletion job runs daily and removes statistics older than 12 months from the live
database. The privacy notice also describes the database's 30-day recovery backup policy.

The appearance selector uses the local `starlight-theme` preference only to remember System,
Light or Dark. Removing the statistics client does not eliminate requests needed to serve the
website or establish the absence of hosting logs. Processing purposes, recipients, retention,
the required privacy notice and any applicable consent remain under the audit in #19.
Analytics may be introduced only after that processing and its release requirements are assessed
and reviewed; self-hosting or a cookie-free claim alone does not clear them. Do not claim legal
compliance, zero processing or measured discovery outcomes from this build check.

## CV download

The About page offers the CV as an A4 PDF at `/pdfs/nikolai-emil-damm-cv.pdf`. It is not a checked-in
file: the native content builder renders it during `npm run build` and before `npm run dev`
from `src/data/cv.ts`, using the same palette and installed font packages.

`src/data/cv.ts` is the single source for the CV. The production build checks the generated
PDF and the download link on both About pages. When the content changes, bump the `updated`
date in `src/data/cv.ts` so the PDF says when it last changed.

## Blog editorial standard

The article footer's modification date comes from the committed history of that content file,
not the build or deployment date. The publication date remains the post's explicit frontmatter.
All maintained builders fetch complete Git history. The shared production build rejects
shallow, absent, enclosing or unreadable history rather than publishing misleading freshness.
Use a complete checkout for local production builds; for an existing shallow clone, run
`git fetch --unshallow` before rebuilding. Git-less source archives cannot establish these dates.
An untracked article has no committed modification date and fails the content build.
`bash scripts/journal-history.test.sh` exercises real commit histories and the checkout depths
configured by CI's preview and production runtime builders. Article revisions advance the date;
unrelated commits do not. Publication, provider authority and portal rollout boundaries are unchanged.

The blog is a maintained product for people outside the repository, not a release-note feed or an
internal engineering diary. A worthwhile post starts from a real audience and problem, helps readers
understand why the work matters, and gives them a useful next step.

Use this high-level story shape: **Problem → Why it matters → What Devantler Tech built → Verified
outcome and trade-offs → Next step**. Define unavoidable jargon and explain where the product fits in
the wider portfolio. Link to deep implementation detail instead of making it the opening premise.
Never invent first-person experience, users, testimonials, adoption numbers, or precision that the
available evidence cannot support.

For an honest update on work still under way, use **Problem → Why now → Current status → Shipped
versus planned → Known unknowns and trade-offs → Next step**. Label shipped and planned work plainly;
do not turn intent into an implied outcome.

New posts and material updates to existing posts follow the same quality bar:

- Start from current, privacy-safe quantitative or qualitative evidence: recurring questions,
  adoption/onboarding friction, a meaningful shipped outcome, stale positioning, or an important
  lesson whose claims can be verified. Page views alone are not proof of value.
- Use complete frontmatter: intentional title, date, authors, useful tags, distinct description and
  excerpt, and a relevant cover image with descriptive alt text.
- Verify every command, product/version/license statement, screenshot, example, and link against the
  current portfolio. Refresh useful old posts when those facts or their positioning change.
- Keep the presentation skimmable and professional: a clear opening, descriptive headings, short
  paragraphs, purposeful visuals, and a relevant call to action.
- Verify follower-facing distribution: RSS inclusion, social/OG presentation, and a measurable CTA.
  Preview the result across mobile, tablet, and desktop, then run `npm run build` from the repository root before
  opening the draft PR.

### Show a post from a set time

Give the post `visibleFrom` next to its `date`, as quoted text with a time and an offset:

```yaml
date: 2027-01-05
visibleFrom: "2027-01-05T07:00:00+01:00"
```

Merge and release it before then. The site hides it until that time and then shows it without
a merge, a release or a restart, together with the lists, topics, feed and sitemap. The published
package holds one extra, fully checked build for every such time, and the server picks the right one
for each request. Each of them adds about half a minute to the package check in CI. A future `date` without `visibleFrom` stops the build, as does a time that can't be read or
falls on another day. A `draft: true` post is never built. The post's text is public in this
repository from the day it is pushed. Leave `visibleFrom` in place afterwards: a
build made after the time simply includes the post. The front page's availability line follows
`openForProjectsFrom` in `src/data/schedule.mjs` in the same way, and the introductory offer leaves
the prices and answers at `launchOfferEnds`. The free website check appears at `websiteCheckFrom`, and the page for coaches and therapists at `coachPageFrom`. The terms keep it, because they state its last day and
orders placed before then still count. To see a later version locally, build with `PUBLIC_SITE_AT` set to a time.

Before CI accepts the package, it checks every post that is still hidden. No page, file name, feed or
sitemap may name the post, its title or its cover before its time. At its time the post must open, and
the Journal, the feed and the sitemap must name it. If the check fails, its message names the post, the
version of the site and the file. Look at what your change made that file say. Never move `visibleFrom`
to get past it.

### Give a post a Danish version

Only posts for buyers get one. Technical posts stay in English, and there is no Danish list or feed.

Put the text in `src/content/docs/da/blog/` under the same file name as the English post, with three fields:

```yaml
title: "Det skal du have klar, før du bestiller en hjemmeside"
description: "…"
coverAlt: "Illustration af …"
```

Write it for Danish readers instead of translating word for word, and link to the Danish pages. The date,
`visibleFrom`, the author and the cover come from the English post, so both appear at the same time. The
build stops if the English post is missing or a draft. The two pages then link to each other as language
versions, and the check of hidden posts covers the Danish title and page too. Tables and diagrams aren't
supported yet, because the controls around them only have English labels.

Publication cadence is a prompt to review opportunities, never a reason to create filler. Record the
intended reader outcome before publishing and revisit privacy-safe aggregate signals after the chosen
measurement window to improve, redistribute, update, or retire the content.

For a substantive publication or refresh, keep one experiment issue open with the audience, evidence,
hypothesis, success proxy, measurement window, and follow-up date. Close its delivery child when the
post merges; close the experiment only after recording the measured outcome and resulting decision.
A post that is still being measured never stops the next one. Publish at most one a week, so that each
can be measured by itself.

## Public product catalogue

Projects selects up to six curated public tools alongside the public website example and hosting.
Historical links remain available separately.
`src/data/public-products.json` holds the full curated bilingual descriptions. Keep the product set
in `src/data/projects-inventory.txt` in sync. The drift check also accounts for every portfolio
submodule and compares the Actions and reusable workflows with the shared automation revision
pinned by the monorepo. The production contract verifies the rendered catalogue. Historical
automation bookmarks lead to the maintained `.github` catalogue. Repository licences govern
reuse. The source of the pre-alpha game World at Ruin is available for study.

`src/data/github-stars.json` is generated with an explicit UTC observation date. Cards sort by GitHub
stars descending, then repository name. In the legacy rollback, its leading six cards are visible
and the remainder sits in a native disclosure. Normal output has only the curated selection of up to
six maintained tools; `more-public-products` remains a hidden historical anchor, not a remainder disclosure.
Builds and visitors need no GitHub connection. Refresh the snapshot when
updating the catalogue and during the monthly site content review:

```sh
bash scripts/refresh-public-stars.sh
```

The refresh requires authenticated `gh` and `jq`. It validates every selected repository as public,
unarchived and present exactly once before atomically replacing the snapshot. Failed or incomplete
reads leave the existing file untouched; missing or invalid counts fail the build rather than
silently becoming zero. The production build checks ranking, the collapsed remainder, bilingual
routes and failure cases. Review and commit the generated snapshot alongside catalogue changes.

## Feature flags (build-time)

Part of the portfolio-wide **feature-flag-first delivery** program
([monorepo#2059](https://github.com/devantler-tech/monorepo/issues/2059)): unreleased content or UI
lands **behind a default-off flag** so it can ship latent and be previewed before it goes live.

The site is a **pure static build**, so flags are **baked at build time** — there is no runtime,
per-user, or percentage evaluation. Flipping a flag means a **rebuild + redeploy**. (Live/per-user
rollout would require an SSR/hybrid adapter or a client-side [OpenFeature](https://openfeature.dev/)
web island — explicitly out of scope for the static site today.)

### Native server-only settings

`web/src/env.ts` declares strict build-time values through SvelteKit's environment module.
`FEATURE_COMPANY_IDENTITY` and `FEATURE_OFFER_COPY` independently default to false; ambiguous
values fail. Company identity requires its separately validated address, confined to the two
company documents. Production publication explicitly enables identity and the revised offer.
Local tests use a fictional address; never copy private production input into fixtures.

`PUBLIC_CONTENT_PROFILE=production-template` retains the Go runtime's address placeholders.
Other builds use `default`. Invalid profiles fail. The old frontend selector is retired: every
build is Svelte. Obsolete preview/client/featured combinations unsupported by the current public
presentation fail rather than silently changing the requested result.

To build the revised offer locally, run `FEATURE_OFFER_COPY=true npm run build`.
Restart a running preview after rebuilding. The company matrix in
`scripts/check-svelte-company.sh` covers unset/false settings, published identity, independent
revised offers and runtime templates, plus invalid inputs and private-diagnostic controls.

### Lifecycle — remove the gate once shipped

After reviewed activation and live proof, remove a temporary release setting from
`web/src/env.ts`, simplify its consumers, and remove obsolete build invocations in the same PR.
Only genuine operational settings remain long-lived. Frozen publication artifacts and historical
Git revisions remain recovery evidence; there is no second application or frontend recovery input.

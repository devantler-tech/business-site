# AGENTS.md — business-site

Devantler Tech's public English/Danish business website, Projects catalogue and journal.
This file is canonical; the monorepo's reviewed
[shared engineering contract](https://github.com/devantler-tech/monorepo/blob/main/AGENTS.md)
also applies. Use isolated worktrees, signed commits, issue-backed draft PRs and current-head
review/CI/user-path evidence. Never use an admin merge bypass or request Copilot review.

## Layout and ownership

- `web/` is the sole public application, built with SvelteKit and Svelte. Root `src/`
  and `public/` retain framework-neutral copy, authored Markdown, images and downloads.
  Local builds, publication and both Go package profiles always use Svelte. The retired
  frontend release flag has no effect; Astro applications, compiler and recovery option are removed.
- English/Danish Home, About and Projects, the complete English Journal, RSS, discovery assets
  and historical redirects are permanent. Preserve incoming heading bookmarks, the Devantler
  Tech favicon (`public/favicon.png`, the green "D" icon) and the header wordmark
  (`src/assets/brand/`), which the maintainer approved on 2026-11-15. Never invent Danish
  article routes.
- The site has no technical guides. The maintainer retired the template guides and the
  Agentic Engineering page on 2026-11-22 (#697): the template READMEs are their documentation
  and the Journal post carries the process diagram. Their old addresses stay as `noindex`,
  bookmark-preserving redirects listed in `web/src/retired-guides.ts`. Link to a template's
  repository rather than adding a guide page for it.
- `src/data/build-content.mjs` compiles the maintained Markdown with Satteri, YAML metadata,
  Expressive Code, Sharp and the existing CV renderer. Journal sources use `.md` files.
  Catalogue/CV legacy metadata remains available to the cross-product drift guards.
- `scripts/build-journal-reference.sh` prepares source-bound content under ignored
  `.generated/`; the normal build invokes it automatically. Use it before standalone
  `web/` builds. Complete own-source Git history, before/after input fingerprints, exact
  inventories, asset digests and independent refusal controls remain mandatory. Diagrams
  use only their locally bundled Mermaid graph; ordinary code retains its native copy controls.
  The `/_astro/` image URL namespace is retained for compatibility and has no Astro dependency.
- `web/src/env.ts` retains strict, independent default-off company/offer settings. The postal
  address is confined to the two enabled disclosure documents. Shared layout/load data never
  carries it; runtime template placeholders remain escaped. Public invitation copy does not
  activate Go portal capabilities. Read `web/README.md` for builds and verification.
- Framework-neutral homepage and quality copy lives in `business-copy.ts` and `client-copy.ts`
  under `src/components/business/`. Portfolio descriptions, presentation and bookmark aliases
  live in `client-products.ts` and `portfolio-content.ts`; KSail leads the tools and the others
  follow their stars. Keep the shared bookmark controller. The menu's service pages live in `service-navigation.ts`.
- The adapter supplies canonical sitemap membership, excluding redirects/noindex disclosures.
  The publication validator independently checks the full route inventory, local dependencies,
  visitor privacy, forbidden private output and this build's complete file hashes/nonce.
  It adds no CNAME and refuses a CNAME or copied `publication-source.json` receipt.
- `docs/README.md` contains the editorial, localization, catalogue and feature-flag standards.
- `server/` contains the default-off Go/PostgreSQL browser identity boundary. Read
  `server/AGENTS.md` before changing it. The platform runtime ships its handlers default-off;
  production sign-in is switched on, invite-only, by the platform's `business-site-runtime`
  portal settings (#302, devantler-tech/platform#6389). Requests and quotes are on there for the
  maintainer's test customers (devantler-tech/platform#6836); payments remain disabled, and no
  real customer is invited before the maintainer says so. Customer identity uses dedicated customer Dex and self-hosted
  ZITADEL; read `server/CUSTOMER-IDENTITY.md`. The explicit offline preparer has no
  deployment, user-provisioning or portal-activation authority. Customers sign in with a
  ZITADEL password plus MFA or, optionally, GitHub through ZITADEL; other social logins are deferred.
- ZITADEL is never built, patched or redistributed here. When the portal is activated, #305
  runs the official upstream image unmodified, pinned by digest and branded only through its
  native Label Policy. Upstream does not sign its images, so no signature is verified. Read ADR 0031.
- Private portal presentation uses Go templates and native forms. Contact responses
  buffer the complete private frame and revalidate the original durable session/client
  after SDK waits. The separate mandatory `contactintegration` suite exercises the
  retained HTTP journey and authority checkpoints without a Node worker. ADR 0017
  records the rejected private-frontend experiment; public Svelte remains selected.
- A portal button that deletes or removes something is red (`danger-button`, or `danger-link` for a
  link), names what it deletes and stays greyed out until its fields are right. Ask in a dialog on
  the same page and return there. `TestEveryDeletionIsRed` checks the color and the typed text.
- Operators use the real company workspace as customers. Company access is independent
  of ordering.
- `.github/workflows/ci.yaml` validates source and uploads a downloadable production preview.
- `deploy/` is the Kustomize package for the namespace-bound Platform WebApp contract;
  read `deploy/README.md`, including its [agent rules](deploy/README.md#agent-rules), before changing it.
- The platform serves devantler.tech from that signed runtime; GitHub Pages is retired
  (devantler-tech/platform#6177). `scripts/publishing-contract.test.sh` refuses any workflow that
  builds or deploys a Pages site. Both former Pages publishers remain only at historical
  immutable Git revisions.
- New architecture decisions belong only in `docs/adr/`. Existing monorepo decisions remain
  in their original repository; the source snapshot and asset provenance are linked in the README.

## Maintenance

Use Node 26.15.1 or later in the Node 26 line, npm 11 and `LC_ALL=C`. Application workflows
install the exact version pinned in `.node-version`. Keep package engines aligned with
that minimum and the frontend's Node type definitions aligned with the Node major.
The immutable shared release-only workflow separately uses Node 22 and aligns npm 11 before
running semantic-release.
From this repository's root:

```sh
npm ci
npm --prefix web ci
npm run build
node --test scripts/public-build.test.mjs scripts/public-build-contract.test.mjs
bash scripts/check-svelte-frontend.sh
# Also requires the exact Go compiler and BOTH disposable database fixture URLs
# from server/README.md; missing database proof fails, never skips:
bash scripts/check-go-contact.sh
node --test scripts/go-contact.test.mjs
node --test scripts/identity-cohorts.test.mjs
bash scripts/npm-toolchain.test.sh
bash scripts/dependency-overrides.test.sh
bash scripts/audit-dependencies.test.sh
bash scripts/scan-go-source.test.sh
bash scripts/publishing-contract.test.sh
bash scripts/runtime-release.test.sh
bash scripts/runtime-verification.test.sh
bash scripts/runtime-publisher-contract.test.sh
bash scripts/runtime-admission.test.sh
bash scripts/runtime-release-start.test.sh
bash scripts/portal-release.test.sh
node --test scripts/tenant-package.test.mjs
# Actual Docker runtime check; CI supplies its newly built production image:
node scripts/tenant-runtime-smoke.test.mjs
bash scripts/package-go-notices.test.sh
bash scripts/check-active-projects-drift.test.sh
```

Audit dependency changes with `scripts/audit-dependencies.sh` from the repository root. The real
cross-product drift check runs in the monorepo against its pinned site and maintained `.github` catalogue;
standalone CI exercises the checker's hermetic fixtures. The production build verifies the CV download.
Do not substitute fixtures for the aggregator's cross-product validation or weaken a failing check.

Exercise English/Danish Home, About and Projects, journal navigation, old project and
retired-guide redirects/bookmarks, the CV, keyboard disclosures, mobile layouts and synchronized
System/Light/Dark appearance before promotion. Stop any local preview server after checking it.
Run `npm run check:changes` before every push: it finds unknown words, repeated code, unformatted Go
and spaces at the end of a line in seconds, which CI needs 20 minutes for.
The local duplicate check and MegaLinter read `.jscpd.json`. Check the package lock and the installed
MegaLinter detector when updating either version. Run the duplicate fixture and compare both scans on the
same source before making a detector upgrade required. Review the additional findings before adopting it.
`CI - Required Checks` aggregates every applicable CI job with `always()`. Merge is squash,
pinned to the reviewed head, after the repository's ordered review lanes and complete readiness
preflight. The platform serves the signed runtime. GitHub Pages is retired.

**Follow your change through rollout.** When `RUNTIME_AUTO_RELEASE_ENABLED=true`,
`auto-release-runtime.yaml` looks every ten minutes for a new `feat` or `fix` since the last
stable version. It takes the newest signed commit on `main` once its own push CI succeeds.
Several merges can ship together. Keep work that has to wait behind a switch that is off or
in a pull request labelled `blocked`. Keep the dates on scheduled content.

Scheduled releases check the [production reservation](https://github.com/devantler-tech/platform/issues/9008)
when selecting a commit and again before handing it to the release job. They wait while the issue
is open or unreadable. Let queued and running releases finish before starting server work.
To pause the website separately, set `RUNTIME_RELEASE_PAUSED=true`, then set it to `false` to resume.
The next check picks up outstanding work. Leave `RUNTIME_PUBLICATION_ENABLED=true` for publication.

1. Watch `publish-runtime.yaml` and check its receipt for the source and version. Production
   takes that version and migrates the database. Check the changed pages on the live site.
2. For server or portal changes, check the signed-in walk for that version. It uses made-up
   people on a closed network. Watch the issue **Signed-in portal check failed** for failures.
3. Write the live version on the issue. If something breaks, fix it on `main`.

Automatic starts are off by default. For manual releases, recovery and the checks before
turning them on, see [When a release gets stuck](docs/README.md#when-a-release-gets-stuck).

## Content boundaries

Read `docs/README.md` before editing public content. Public page routes live in `web/src/routes/`.
Journal posts live in `src/content/docs/blog/`, and Danish versions of posts for buyers in `src/content/docs/da/blog/`.
Edit bilingual catalogue descriptions in `src/data/public-products.json`; set changes must also
update `src/data/projects-inventory.txt` and the dated stars snapshot.
Keep KSail brief and linked to ksail.devantler.tech rather than duplicating its documentation.
`src/data/cv.ts` is the CV source; builds generate the PDF.

Write concise, reader-facing present-state copy, verified outcomes and a clear next step.
Follow the editorial standard for posts and material updates; never invent experience or numbers.
Unreleased UI/content stays behind a default-off server-only Svelte release flag until reviewed activation
and live proof; remove the flag once shipped. Never hand-edit generated output or edit a journal
post during a project-description sync.

Describe an honest one-person business. Do not invent company/contact/customer facts, reveal a
private address, claim statutory compliance, or add purchases/subscriptions. Confirmed company
identity lives in `src/data/company.json`: Devantler Tech, CVR 46830385, an ordinarily
VAT-registered sole proprietorship, Nikolai Emil Damm and `ned@devantler.tech`. The maintainer
confirmed the VAT effective date as 20 October 2026; this is owner confirmation, not an agent's
independent registry inspection. Registration/contact follow-up
[monorepo#3917](https://github.com/devantler-tech/monorepo/issues/3917) remains open for the public
required address disclosure and deployed English/Danish proof. The maintainer has confirmed
mail receipt and allows the registered address on the website only where legally required;
keep the street address out of public backlog evidence. The default-off
`FEATURE_COMPANY_IDENTITY` source default keeps ordinary local builds closed; the
production-template packager explicitly enables the footer, email route and required disclosure,
whose address the runtime reads from its private projected file.
The same release enables the EN/DA privacy notice and customer terms (`/privacy/`, `/terms/`),
whose copy lives in `src/components/business/legal-copy.ts`. The privacy notice's portal
section is behind `FEATURE_PORTAL_PRIVACY`, off by default and on in the production-template
packager. That release goes out together with the platform switching portal sign-in on,
invite-only (#302, devantler-tech/platform#6389), so the notice and the processing it describes
start together; `scripts/vat-activation.test.mjs` pins it there. The standard add-ons list on the
home page stays behind the default-off `FEATURE_ADDONS` until portal ordering is activated, which
flips its `false` pin in `scripts/package-runtime.sh` and `scripts/vat-activation.test.mjs`.
They link to the address rather than repeat it. Change them with any change to hosting, providers, retention, prices or terms
(#19); never call the business compliant.
When a change to the terms matters to customers who have already ordered, email each of them what
changes and from when. Nothing sends this by itself, so prepare the text in English and Danish and
ask the maintainer to send it. Correcting a typo doesn't count (#905).
Publish the maintainer's fixed VAT-inclusive prices (15 November 2026): DKK 6,000 plus optional
hosting 300/month for a website, 15,000 plus 800/month for a focused first app version, and
9,500 plus 500/month for a service. Each total includes 25% Danish VAT; never add VAT again.
The first consultation is free. Customers who agreed to the previous offer, whose hosting
included clearly bounded feature requests, keep it. Preserve the terms already agreed with
each customer. The launch offer (`launchDiscount` in `business-copy.ts` and
`server/internal/identity/offerings.json`) gives the first 50 customers who order with hosting
25% off the one-time price only; remove it from the site when the 50 places are taken.
VAT-inclusive prices and current company facts are permanent in the frontend and every package
profile. The production-template packager enables company identity and
the reviewed private/business customer invitation for Denmark and the EU, and publishes the
revised offer below. Scope, price and applicable VAT are confirmed before agreement, and
outside-EU projects require a separate assessment before any offer. Every package uses the same
approved price state; no historical no-VAT setting remains.
This public invitation does not authorize portal orders or change server-side country eligibility.
Monthly quotes are rounded totals based on hosting costs plus a fixed service fee to Nikolai;
amounts and any changes are agreed before work begins. The portal's generated draft starts from
the guide prices (ADR 0030); the operator reviews it before sharing, and the customer accepts it.
The standard add-ons in `server/internal/identity/offerings.json` are the only extras with fixed
prices; anything else is a fixed quote. When a customer asks for something outside the offer, file
or bump an `addon-candidate` issue that describes only the request, never the customer.
The revised offer is published by the production-template packager through `FEATURE_OFFER_COPY`,
which stays default-off in source until #18 removes it after live proof. Hosting covers
monitoring, backups, bug fixes, security updates and routine maintenance. Slow, Medium and Fast
Pace cover new features of all sizes at DKK 500, 1,500 and 3,000 per month including VAT. A
higher tier goes first, but a request within its share waiting seven days goes ahead regardless
of tier. Delivery timing depends on the work and available capacity.
Past a used-up monthly share, requests wait behind all other work until the 1st; never put Pace
hours in customer-facing copy. Hosting is paid in advance from the 1st after the order, with
no part months. Pace ordered at checkout waits for completion. For the first paid month,
tier changes and older agreements, see [Pace and fair use](server/BILLING.md#pace-and-fair-use).
A project cancelled after the withdrawal period costs 0, 25, 75 or 100% by stage, with 25 and 75
lowered when less of the work is done, confirmed to the customer in writing before it takes
effect (#891); a portal flow for it (#899) waits for real demand.
Obtain agreement to a higher hosting price before the change starts or the price applies.
Keep the homepage, terms and generated quotes on the same offer. A generated quote stores the
hosting paragraph and VAT line as its monthly terms within 600 characters, so detail goes in the
terms. The portal uses the offer recorded in the complete bilingual terms from its admitted
public artifact.
Human support hours and response expectations are agreed for each project.
Review and verify the bilingual release before retiring the gate with #18.
Preserve real portrait/screenshots/diagrams and generated-art provenance.

Scripts are Bash or Go, never Python. Stage explicit paths; never discard another session's work.

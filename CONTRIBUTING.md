# Contributing to the website

Useful first contributions include a clear wording correction, a broken-link fix, an accessibility
improvement or an accurate English/Danish project description. Discuss the problem in an
[issue](https://github.com/devantler-tech/business-site/issues) before substantial work so the
maintainer can agree on scope. Follow the inherited
[Code of Conduct](https://github.com/devantler-tech/.github/blob/main/.github/CODE_OF_CONDUCT.md).

Do not put vulnerabilities, credentials, personal data or private operational details in a public
issue, PR or commit. Follow the inherited
[security policy](https://github.com/devantler-tech/.github/blob/main/.github/SECURITY.md): use this
repository's private reporting option when available; otherwise request a private channel without
disclosing sensitive details and wait before sending them.

## Set up your own copy

Use Git, Bash, the Node 26 version in [`.node-version`](.node-version), npm 11, `jq` and
Mike Farah's `yq` v4. The documented fixture checks rely on the syntax of these YAML and JSON tools.
These checks install repository dependencies, but do not require
publishing credentials, a cluster or a production database. Fork the repository on GitHub, then
replace `YOUR-GITHUB-LOGIN` with your own login. From your chosen checkout directory:

```sh
git clone https://github.com/YOUR-GITHUB-LOGIN/business-site.git
cd business-site
git worktree add -b docs/my-first-change ../business-site-first-change HEAD
cd ../business-site-first-change
npm ci
npm --prefix web ci
```

Read [AGENTS.md](AGENTS.md), the canonical contract, before editing. Always make changes in your
own isolated worktree, as above; do not share another session's physical checkout or discard its
edits. In the steps below, "repository root" means the root of that worktree.

## Make one focused change

Application paths are relative to the repository root:

- Business-page translations and offer copy live under `src/components/business/`; preserve both
  languages and do not invent prices, promises, client outcomes or company facts.
- Journal posts use Markdown files under `src/content/docs/blog/`. Follow the
  [editorial standard](docs/README.md#blog-editorial-standard) before changing a post.
- Catalogue descriptions belong in `src/data/public-products.json`. Changes to the set also need
  its legacy inventory and dated stars snapshot; follow the
  [catalogue procedure](docs/README.md#public-product-catalogue). Its refresh needs `gh` and `jq`
  with read-only GitHub access, unlike ordinary local content work.
- CV data belongs in `src/data/cv.ts`; keep its documented roster and update date consistent.
- The SvelteKit public frontend lives in `web/`; its [guide](web/README.md) describes
  installation, enabled/disabled checks and the current migration boundary.
- Contributor reference and architecture decisions live in `docs/`. Do not hand-edit generated
  `dist/`, the CV PDF, generated snapshots or dependency lockfiles; follow the documented generator.

For a first change, correct a small paragraph or link in an existing page, preserving its Markdown
frontmatter and asset attribution. Preview the affected page with
`npm run dev -- --host 127.0.0.1`, then stop the server with Ctrl+C. New or unreleased UI/content
uses the existing default-off release-flag procedure; a documentation change is not activation
permission. Do not introduce confidential examples or use real residential addresses in tests.

## Register a Devantler Tech application in the portal

When a first-party application is already running and should appear in the company workspace,
put its entry in `.github/devantler-tech.yaml` on the application's default branch. Use a
stable key for the application. An operator must add the repository to the portal's read
policy if it is missing. Once registration is enabled, the next successful read starts
registration from the merged declaration.

For every new company application with Pace, include both choices. Use the same
entry on the next read to change either choice. The example uses a made up site.

```yaml
applications:
  - key: atlas-guide
    title: Atlas guide
    product: website
    address: https://atlas.example.invalid/
    pace: pace-slow
    suggestions:
      enabled: true
      goLive: automatic
```

Set `goLive: ask` to see each change before it goes live. Set `enabled: false`
and leave out `goLive` to stop suggestions. These settings apply only to a
company registration. Leave the release switches off until approval.

Follow the [manifest fields and operator checks](server/BILLING.md#our-own-applications).
The [KHoist declaration](https://github.com/devantler-tech/khoist/blob/main/.github/devantler-tech.yaml)
is a working example of the file format.

Add this first line to get suggestions and see missing or unknown fields in a YAML editor.

```yaml
# yaml-language-server: $schema=https://devantler.tech/schemas/devantler-tech.schema.json
```

## Check before every push

After `npm ci`, run this before you push. It takes a few seconds and needs no build:

```sh
npm run check:changes
```

It looks at everything that differs from `main` and finds unknown words, repeated code, unformatted Go,
broken HTML rules, secrets and spaces at the end of a line. CI scans the whole repository for the same faults and more, but takes
about 20 minutes. If an unknown word is right, add it to `.cspell.json` or, for one file, in a
`cspell:words` comment there. Move repeated code into a shared function.

## Validate from the repository root

After both pinned installs above, run the shared baseline exactly as follows:

```sh
export LC_ALL=C
npm run build
bash scripts/npm-toolchain.test.sh
bash scripts/dependency-overrides.test.sh
bash scripts/audit-dependencies.test.sh
bash scripts/publishing-contract.test.sh
bash scripts/check-active-projects-drift.test.sh
git diff --check
```

The build must finish successfully, emit `dist/` and pass the source and visitor checks,
including the CV download. The Bash fixtures must exit zero. The monorepo runs the live
cross-product inventory check.

Preview the built result with `npm run preview -- --host 127.0.0.1`. Check English/Danish Home,
About and Projects, Journal and technical navigation, existing project redirects/bookmarks,
the CV, keyboard disclosures, mobile layout and synchronized System/Light/Dark appearance.
Check your changed page too. Stop the preview with Ctrl+C. Automated builds do not replace
these observed user paths.

CI additionally checks enabled, explicitly false and entirely unset presentation states and the
portal/package boundary. For dependency changes, follow the clean-install guidance in the
[site reference](docs/README.md#develop) and run `scripts/audit-dependencies.sh`; failures are
not waived. The separate Go module has exact Go, disposable PostgreSQL and packaging requirements
in [server/README.md](server/README.md). Read [server/AGENTS.md](server/AGENTS.md) before backend
changes; never substitute a production database or enable private routes for a documentation test.

The shared Go workflow runs MegaLinter against the server module. Resolve its findings before
requesting review. The portal quality and site build jobs cover their own checks in the CI workflow.

## Submit for review

Set up commit signing before committing. Stage only the files you deliberately changed, then
make a signed commit; for example, for a README-only change:

```sh
git add README.md
git commit -S -m "docs: clarify local website setup"
```

Push your branch to your fork and open a **draft** PR against `main` using GitHub's supplied
template. Use a Conventional Commit title, explain the problem and reader-facing outcome, and
link the issue. Record the checks and user paths actually tried, including failures or unavailable
checks, without implying deployment. Disclose AI assistance when used; Agentic Engineer artifacts
follow the repository's disclosure convention. There is no new source license grant from this guide.

Address review feedback and keep evidence tied to the current head. Promotion requires the
repository's complete readiness and review gates; maintainers squash-merge the reviewed head
after required CI succeeds. Do not bypass a gate or request Copilot review. Publishing and portal
activation are separately authorized operator work, not a prerequisite for your first contribution.

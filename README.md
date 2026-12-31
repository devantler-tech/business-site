# Devantler Tech website

The source for [devantler.tech](https://devantler.tech): an independent software business's
website, public project catalogue and Journal. Visit the published site to
explore the work; use this repository to improve its content or presentation. Home, About and
Projects are available in English and Danish. The Journal and CV are in English,
except that posts for buyers can also have a Danish version.

The public site uses SvelteKit's prerendered static output, served by this repository's Go
runtime on the devantler-tech platform. The same runtime carries a separate, default-off portal
foundation under [`server/`](server/README.md). Its local browser sign-in tests do not establish
production authentication, customer intake or payments. You do not need a database, cloud
account or publishing credentials to work on the static site.

The [SvelteKit frontend](web/README.md) implements English/Danish
Home, About and Projects pages, the complete English Journal and discovery assets.
Every local build, publication and Go package uses Svelte. A native Markdown/content build
retains the complete articles, feed, downloads and the Devantler Tech logo favicon.
See the [Svelte-only decision](docs/adr/0027-svelte-only-public-build.md).

## Run the site locally

Install Git, Bash, Node 26 (26.15.1 or later), npm 11 and `jq` for the build's JSON-based
fixture checks. CI uses the Node version pinned in [`.node-version`](.node-version).
From the directory where you want your checkout:

```sh
git clone https://github.com/devantler-tech/business-site.git
cd business-site
npm ci
npm --prefix web ci
npm run dev -- --host 127.0.0.1
```

Open the local address printed by Vite (normally `http://127.0.0.1:5173/`). Check `/da/` for
Danish and `/blog/` for the Journal. Stop the server with Ctrl+C. This starts only a local
development server; it does not publish the website or enable the private portal.

From the repository root, build and inspect the static output with:

```sh
npm --prefix web ci
LC_ALL=C npm run build
npm run preview -- --host 127.0.0.1
```

A successful build creates `dist/` and passes the embedded source and visitor-page checks.
Use the preview address printed by Vite, then stop it with Ctrl+C. Do not edit `dist/`.
The Journal frame is permanent; rollback requires a reviewed source revert and publication.
The curated portfolio is permanent. Independent company and offer previews are explained in the
[site reference](docs/README.md#feature-flags-build-time).

## Contribute or find the right guide

Start with [CONTRIBUTING.md](CONTRIBUTING.md) for a safe first change, the complete local check
sequence and submission requirements. The [site reference](docs/README.md) covers editorial
standards, bilingual content, the project catalogue, CV and build-time previews.
[Architecture decisions](docs/adr/) explain the site's design; [AGENTS.md](AGENTS.md) is the
canonical repository contract. Backend contributors must also follow the
[portal runtime guide](server/README.md) and its own instructions.

## How a change goes live

On a push to `main`, CI can reuse both images checked by the merge queue for the exact
same commit and workflow. Missing evidence or a repeated queue run means full testing.
Main exercises both images again and publishes and signs the production image. With
`RUNTIME_AUTO_RELEASE_ENABLED=true`, the [automatic release](.github/workflows/auto-release-runtime.yaml)
looks for a new `feat` or `fix` every ten minutes and needs a successful run of main CI.
Once admitted, the checked commit can ship even if another change merges.
The [publisher](.github/workflows/publish-runtime.yaml)
verifies the image and hands it to the platform. Server and portal changes get a signed-in
check against that version.

Automatic starts are off by default. Set `RUNTIME_RELEASE_PAUSED=true` to pause them and
`false` to resume. The next check catches up after a pause or the nightly backup.
[Manual releases](.github/workflows/release-runtime.yaml) remain available either way.
Both paths require `RUNTIME_PUBLICATION_ENABLED=true`. See the
[release guide](docs/README.md#when-a-release-gets-stuck) and
[runtime package guide](deploy/README.md).

A source merge or preview artifact is not publication evidence. Operators check the
[runtime release](https://github.com/devantler-tech/business-site/releases) and the
`business-site-runtime-publication` receipt of its publish run, which records the source revision,
image and public digest, then check the visitor paths. See the
[source ownership](docs/adr/0003-source-owned-publication.md) decision. Publishing the runtime
does not enable the portal, authentication or payments.

## Source, assets and reuse

The initial source snapshot came from
[monorepo commit 830043b5b273229ec029cf51f41fb3b4b6471c0d](https://github.com/devantler-tech/monorepo/tree/830043b5b273229ec029cf51f41fb3b4b6471c0d/docs);
original history remains there. [Asset provenance](src/assets/PROVENANCE.md) and
[illustration prompts](src/assets/editorial/PROMPTS.md) distinguish generated illustrations
from real photographs, captures and authored diagrams.
All rights reserved: you can read this repository, but it is not open source. See the
[copyright notice](LICENSE.md), which also covers third-party material.

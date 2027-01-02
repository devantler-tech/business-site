# Asset provenance — `docs/src/assets`

## `matrix.png`

Homepage hero background for the English and Danish Svelte pages.

- **Origin:** generated once by `docs/scripts/generate-hero.py` (Pillow / `PIL`), a manual
  offline generator that was never wired into CI.
- **Removed generator:** `d847f3b` / [#2232](https://github.com/devantler-tech/monorepo/pull/2232)
  (`chore: remove generate-hero.py, the last Python file in the repo`) — portfolio scripting is
  bash or Go only.
- **Status:** the PNG is the durable asset. Do not reintroduce a Python generator; if the hero
  must be regenerated, rewrite the tool in Go (or replace the image by hand) and update this note.

Closes the acceptance criteria of [#2176](https://github.com/devantler-tech/monorepo/issues/2176).

## `brand/share-*.jpg`

The link previews, in the page's language: one for each service page and the pages below it (#2307),
and `share-en.jpg` and `share-da.jpg` for every other page without its own (#1676).

- **Origin:** screenshots of [brand/share-card.html](brand/share-card.html) at 1200×630, saved as
  JPEG. It uses the maintained logo, Inter and a crop of `profile.jpg`.
- **To change them:** edit the HTML page, run `npm ci`, open it at 1200×630 in a browser with
  each name from its list at the end of the address, such as `#da-websites`, and save each screenshot
  as a JPEG. The text repeats the heading of the page, so change both together, and
  `src/components/business/share-cards.ts` with them. Keep prices and dates out of the picture.

## `agentic-engineering-process.png`

Retired inline diagram from the Agentic Engineering blog post, retained as a historical
asset. It is not consumed by the site. The post now carries the maintained Mermaid diagram
itself; the former `/agentic-engineering/` reference page redirects to it (#697).

- **Origin:** rendered from the earlier Mermaid `block-beta` definition at its historical
  monorepo path, `docs/src/content/docs/agentic-engineering.mdx`.
- **Rendering:** light background, three category boxes, and a numbered serpentine activity flow;
  exported at 3808×2142 (16:9).
- **Status:** this raster is frozen provenance, not a current process reference. Do not regenerate
  it when the maintained Mermaid diagram changes; update the live definition only.

## `editorial/*.webp`

The original workshop illustrations were generated with the built-in image-generation tool on
2026-10-07. The source retains `workflows.webp` and `cloud-fleet.webp` for the Projects content.
[editorial/PROMPTS.md](editorial/PROMPTS.md) records the complete original prompt set, including
the illustrations that were retired.

The topic-specific `editorial/journal-*.webp` covers were generated with the built-in image tool
on 2026-10-09, matching the original workshop series as a style reference. Each current Journal
post has a distinct cover. Repeated views of one article, translated views of one project and
responsive delivery sizes use the same image for that subject. The complete prompts,
including the targeted removal of unintended emblems, are recorded in `editorial/JOURNAL-PROMPTS.md`.
`scripts/check-editorial-assets.mjs` compares decoded image pixels as well as paths, so renaming or
losslessly re-encoding an identical cover cannot make it unique.

These are illustrations, not photographs of company equipment, factual architecture diagrams,
customer examples or product screenshots. The real founder photograph, KSail interface captures
and authored research/process diagrams retain their evidential role. Covers are compressed to
1440-pixel-wide WebP. The site build generates responsive delivery assets.

`editorial/journal-gitops-checks.webp` was generated with the built-in image tool on
2026-12-28 using `editorial/workflows.webp` as a style reference. It replaces the flat
illustration drawn by hand on 2026-12-16 (#1462). The opaque 1440×810 WebP shows blank
sheets on a workshop rail, with one sheet diverted into a tray. The gate and tray fit
in the 1200×630 sharing crop. [Journal cover prompt](editorial/JOURNAL-PROMPTS.md#journal-gitops-checkswebp)

`editorial/journal-open-for-customers.webp` was generated with the built-in image tool on
2026-12-20 using `editorial/workflows.webp` as the workshop style reference. The artwork is an
opaque 1440×810 WebP. The open door, green tag, order sheet and pencil fit inside the 1200×630
sharing crop. [Journal cover prompt](editorial/JOURNAL-PROMPTS.md#journal-open-for-customerswebp)

`editorial/journal-website-checklist.webp` is an exception to the image tool, made on 2026-12-20
(Claude Code): a flat vector illustration drawn by hand in SVG in the series palette and rendered
to WebP with `sharp`. It contains no generated imagery, text or logos. An image-tool cover in the
series style may replace it.

`editorial/journal-fix-or-replace-website.webp` was generated with the built-in image tool on
2026-12-28 and resized to an opaque 1440×810 WebP with `sharp`. The paper browser frame,
screwdriver and cream sheet form the shared cover for the two language versions.
[Journal cover prompt](editorial/JOURNAL-PROMPTS.md#journal-fix-or-replace-websitewebp)

`editorial/journal-who-owns-it.webp` was made on 2026-12-28 (Claude Code) in the same way as
`editorial/journal-connect-two-systems.webp` below: a key with a tag on a sheet of paper, drawn by
hand in SVG and rendered to an opaque 1440×810 WebP with `sharp`. It contains no generated
imagery, text or logos. The key and the tag fit in the 1200×630 sharing crop. An image-tool cover
in the series style may replace it.

`editorial/journal-connect-two-systems.webp` is another exception, made on 2026-12-28 (Claude
Code): two trays joined by a rail, drawn by hand in SVG in the series palette, with paper and
desk grain from SVG noise filters, and rendered to an opaque 1440×810 WebP with `sharp`. It
contains no generated imagery, text or logos. The trays and the sheet fit in the 1200×630
sharing crop. An image-tool cover in the series style may replace it.

`editorial/journal-spreadsheet-or-app.webp` was generated with the built-in image tool on
2026-12-27 using `editorial/workflows.webp` as the workshop style reference, then scaled to an
opaque 1440×810 WebP with `sharp`. The paper grid and the card box fit inside the 1200×630
sharing crop. [Journal cover prompt](editorial/JOURNAL-PROMPTS.md#journal-spreadsheet-or-appwebp)

`editorial/journal-website-cost.webp` was generated with the built-in image tool on
2026-12-28 and resized to an opaque 1440×810 WebP with `sharp`. The illustrated laptop,
blank quote sheets and pencil share a cover across both languages.
[Journal cover prompt](editorial/JOURNAL-PROMPTS.md#journal-website-costwebp)

`editorial/journal-website-maintenance.webp` was generated with the built-in ImageGen tool on
2026-12-28 and resized to an opaque 1440×810 WebP with `sharp`. The two language versions use
this illustration of a laptop, checklist and screwdriver.
[Journal cover prompt](editorial/JOURNAL-PROMPTS.md#journal-website-maintenancewebp)

## `ascoaching-homepage.jpg`

Real desktop screenshot of the public [AS - Coaching, vaner og ro homepage](https://ascoachingogvaner.dk/),
captured in the browser on 2026-12-30 at 1440×900. It shows the public opening section and portrait, not an
invented design or a generated illustration. The build makes small versions for each screen, and
Home links the original for visitors who choose the larger view. `ascoaching-phone.jpg` is the same
page on the same day on a phone screen of 390×844. Family-work examples are
not presented as paid client commissions.

## `ksail-desktop.png`

Real native-window capture of the installed KSail macOS desktop application's cluster overview,
captured on 2026-10-09. At the maintainer's request, deterministic opaque masks conceal cluster
and node identifiers, provider/namespace, workload names, absolute topology/capacity values,
endpoint, versions and configuration. Anonymous relative utilization graphics remain; no
healthy-operation or customer-environment claim is made. The native title bar was cropped out,
excluding the computer-use badge and pointer. No data or interface was generated with AI.

Only read-only cluster navigation/refresh was used: no provisioning, deletion, assistant request,
credential changes or plugin installation. The private original is not committed. Astro generates
the delivery WebP from this redacted capture. It is linked as an optional interface detail rather
than displayed as the product's main image; both language notes disclose the redaction.

## `wedding-guest-demo.jpg`

Real browser capture of Wedding App's signed-in local guest demo, captured on 2026-10-07
from the reviewed application source `dcf337b61ed342be615240b474c29894e729bf9e`.
Its documented database-free demo login was used, not a production guest account.
Local-only display substitutions removed the guest/couple names, event date, venue/address,
countdown values and venue background before capture. No guest list, gallery photographs,
schedule, invitation code or private URL appears in the image. These substitutions are not
application changes and are not deployed. The card identifies this as an anonymized demo;
Astro emits responsive thumbnails and links the original anonymous capture for enlargement.

## `film/`

The silent 30-second film on the front page (#2181), made on 2026-12-30. It comes in English and Danish,
wide for computers and tall for phones, each as AV1 and H.264. The still picture is the first image of the same film.

- **What is real:** the portal screens are drawn from this repository's own templates, texts and styles at
  `482763b`. The film leaves out parts of each page so that the rest can be read.
- **What is made up:** Corner Bakery (its Danish name too), its website, request and acceptance. It is no customer,
  and the page says so.
- **Pictures:** the counter, the bread and the buns were generated with OpenAI's image tool. They show no
  real place, person or product.
- **To change it:** `film/film-source.zip` holds the source, the storyboard with every word and picture
  prompt, and a README with the two build commands. The site does not use the archive. Change the film when
  the portal's request, approval or project page no longer looks like it.

## `brand/`

The Devantler Tech logo the maintainer approved on 2026-11-15, as vector source files. The
square icon `devantler-tech-icon.svg` is a rounded square shaded from `#5BFF3C` to `#2CE00E`
around the brand green `#39FF14`, with a fine white edge highlight and a custom near-black
`#0A0D0B` "D" whose top-left corner is cut at 45°. The two wordmarks let that icon's "D" start
"Devantler": `devantler-tech-logo-dark.svg` sets "evantler" in `#F1F5F1` and "Tech" in
`#39FF14` for dark backgrounds, and `devantler-tech-logo-light.svg` sets them in `#0A0D0B` and
`#15803D` for light backgrounds.
All letters are converted to outlines (Inter, SIL Open Font License), so no font is needed to
draw them. The site header shows the wordmark that matches the page's theme, and
`public/favicon.png` is the icon exported at 256×256. Export other sizes from the SVGs rather
than scaling another PNG.

`editorial/journal-website-handover.webp` was generated with OpenAI ImageGen on 2026-12-28 and resized
and encoded to an opaque 1440 × 810 WebP with Sharp 0.35.6. The English and Danish supplier handover
articles use the same cover. The prompt requested a lifelike editorial still life with a plain blue
envelope, an unlabelled checklist, brass paper clips and a pen on a dark oak desk in soft afternoon
light, with no logos or lettering.

`editorial/journal-accounting-connection.webp` was drawn for this repository as an SVG by an AI coding
agent on 2026-12-28 and encoded to an opaque 1440 × 810 WebP with Sharp. The English and Danish articles
about connecting a system to e-conomic or Dinero use the same cover. It shows no product, logo or lettering.

`editorial/journal-web-app-cost.webp` was drawn for this repository as an SVG by an AI coding agent on
2026-12-29 and encoded to an opaque 1440 × 810 WebP with Sharp. The English and Danish articles about
what a web app costs use the same cover. It shows no product, logo or lettering.

`editorial/journal-digital-grant.webp` was drawn for this repository as an SVG by an AI coding agent on
2026-12-29 and encoded to an opaque 1440 × 810 WebP with Sharp. The English and Danish articles about
grants for a digital project use the same cover. It shows no product, logo or lettering.

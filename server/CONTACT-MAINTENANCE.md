# Private presentation maintenance inventory

The ordinary Go suite checks all 98 real private documents: 24 portal, 12 contact,
38 request and 24 triage documents. The retired invoice and credit screens
(#117, #120) left the inventory with their 22 documents: the credits template,
three triage invoice states and two portal error states, in both languages. Both languages, complete frames,
native forms, escaping, accessible associations and declared error states remain
mandatory. The test uses actual page builders and templates with fictional display
values; it does not authenticate a person or prove browser accessibility.

The separate work-review inventory adds eighteen real EN/DA documents in the same
Go frame: absent/current/paused/expired/selected, eligible/ineligible funding review,
bounded terminal history and closed funding gates with revocation retained. Its
explicit form comparisons, exact displayed facts, active section associations and
negative controls live in `work_review_render_test.go`. Shared frame, actual-route
and quality checks cover this fifth template. The remaining original frozen
body references are unchanged; no new renderer output is used to regenerate them.
The frame references have reviewed records for branding and localized public
navigation (see below).

From `server/`, with the exact compiler in `go.mod`:

```sh
GOTOOLCHAIN=local go test -race ./internal/identity \
  -run '^TestContactMaintenance' -count=1 -timeout=30s -v
```

This inventory is also part of the unconditional full-module race/coverage suite.
The separate mandatory `contactintegration` and `contacttrialintegration` suites
exercise actual TLS, restricted storage, native journeys, session/client authority
and real process restart. None requires a private Node rendering worker.

## Complete document expectations

Each document has a complete parsed frame expectation covering brand, skip link,
language navigation, metadata, stylesheet and script. Main attributes remain exact.
Every contact main additionally matches a complete independently frozen tree,
including its title, introduction, section, forms, messages and local links.
Missing, hidden or inert forms, labels and help cannot satisfy the controls.

`maintenanceMainDigest` retains node types, text, namespaces, ordered attributes
and children. The contact projection ignores only compiler comments, attribute
order and ASCII indentation between block containers, preserving prose and label
boundary spaces. Parsed inputs and rendered evidence are not rewritten. Normal
and task bodies use separate explicit expectations; the task hint is not removed
from its fingerprint.

The non-contact oracle covers 86 documents in explicit state order. There are
84 distinct reference bodies: sharing-invalid and sharing-conflict intentionally
have the same portal main in each language. Controls do not claim to distinguish
those aliases. Each draft's real random submission key must first satisfy its
unique native input, expected state and 26-character RFC 4648 base32 shape before
being represented by the fixed fictional key. Missing, duplicate, malformed and
misplaced keys fail. The request inventory checks the exact localized headings
for shared proposals and current acceptances before comparing the complete body
against its frozen reference. The frozen body still checks their placement and
all surrounding markup.

Refusal controls damage full frames and each structural contact element, remove
non-contact bodies, change headings and substitute genuinely different same-language
states. They exercise the selected complete expectations, not renderer-derived
expected values. The maintained inventory has no compiled-fragment consumer or
fragment-only acceptance grammar.

## Frozen provenance and ordinary private screens

The original immutable reference is `a1be78797e7886e3eb57605792027af6d4811add`.
Its fixture is `portal_links_test.go` blob
`056f8203b2ebd224e1f9f2caed2eb411f9189f0d`; its four non-contact templates are:

| Template      | Git blob                                 |
|---------------|------------------------------------------|
| portal.html   | b2edf7e0cd15385c1d7f15a44bd2253f46ecc84d |
| requests.html | f491986e1d19ebbfd7c838f6777fd638fe09d5a9 |
| triage.html   | fd22f5ee2716adb1a9d2c0cfa5736b1b8c1890f9 |
| credits.html  | dd0840fb0a42a2e82a6f08eaca4a7d0838eb6ed3 |

### Re-recorded frame references (Devantler Tech brand, 2026-11-16)

The frame references were re-recorded once, on purpose, when the portal took the
Devantler Tech brand. Every private page now links the tab icon
(`/portal/assets/icon.png`) in its head. Its header brand link now shows the
theme-matched wordmark images, named by `aria-label="Devantler Tech"`, instead of
the text "Devantler Tech". That changes the head and header of all 98 documents and
nothing inside `main`.

Before recording, the rendered frames of every document were compared with the
previous source's frames. Those two edits were the only differences. The new frame
references were then recorded from the branding change's own rendered output, and
the body references were not touched. Any later frame change needs its own
reviewed record here.

### Portal keyboard skip target (2026-12-15, #1426)

The shared skip link is keyboard focusable. It moves focus to the start of the
page content, after the sidebar on operator pages. The rendered-document checks
verify both focus targets. The reference comparison then projects those exact
attributes back to their historical values so the other frame and body checks
can use their existing hashes.

### Shared portal footer and project navigation (2026-12-04, #1007)

The private frame includes a linked brand and footer navigation for contact,
privacy, terms and reviews. The project inbox and request details use the
operator’s shared navigation and content layout. The recorded frame and triage
body capture those changes. The other main-body references still check the same
content. The footer and sidebar tests also check their bilingual labels,
destinations and selected navigation state.

### Request details and offer editor (2026-12-04, #1026)

The detail title names the request in the page and browser tab. The operator
can jump to the offer editor after reading the brief. The read-only and
full-history states omit that action. The 24 triage references record these
layouts in both languages and retain the independent form and navigation
checks. The inbox frame and the other screens keep their existing references.

### Offer follow-up on request details

The sharing case checks the exact localized draft status and its timestamp
between the received date and brief. The validator then compares the rest of
the request page against the existing frozen body. It rejects missing, hidden
or duplicated follow-up entries.

### Review a saved draft

The sharing case specifies the review link to the latest private version and
the edit action in the request header. The remaining page still uses the frozen
reference. Controls reject the wrong version and a hidden review link.

### Empty offer history

The editor on a new request omits the empty offer history. The ordinary
inventory records the two reviewed empty-draft bodies. The before-and-after
comparison checked all 24 triage documents after removing only the exact
localized empty-history block and normalizing the validated draft key.

### Offer version labels

The sharing and withdrawal views check the localized status beside the version
heading. The withdrawal view also checks the button's secondary style. The
inventory compares the rest of each view against its unchanged reference.

The offer editor puts the required service type before scope, and paid
consultation fields sit outside the terms disclosure. The ten editable offer
references record that layout in English and Danish. Read-only and list states
retain their original references, as does the historical task.

### Localized public navigation (2026-11-16, #652)

The ordinary references now record the Danish brand link to `/da/` in all
49 Danish frames and the public return link to `/da/` in the twelve Danish
portal bodies. English links and every other part of all 98 documents are
unchanged. Before recording, both template sets were rendered from the same
fixture inventory against source `93e4324dd9509b95898776c635897354b53f612e`.
Every baseline document first passed its existing frame and body references.
The complete before/after documents then had to match exactly after the two
explicit Danish href substitutions, with only the already-validated random
draft keys represented identically. Any other difference refused recording.
This is a reviewed navigation change, not runtime regeneration of expectations.
All complete counts and negative controls remain; the return journey additionally
checks both literal public URLs, authenticated return, unchanged deadlines and
post-logout refusal over the actual HTTP handlers.

The original tables otherwise remain unchanged apart from removing retired entries.
The historical operator landing documents retain their independently authored
expectation in `operator_reference_test.go`. The current operator workspace uses
its own template. Its twelve English and Danish documents run through the
method-aware link inventory. The authenticated navigation test exercises the
operator landing, customer directory, invitation and audit routes with a signed-in
operator. The four ordinary client landing
documents additionally check the Review Collector's exact placement, wording,
inert iframe and direct link against an independent bilingual expectation.
The rest of each client landing document still matches the frozen body after
that verified section is removed. Historical task references retain their
reviewed values. Missing, incomplete or altered ordinary references fail closed.
The separate ordinary invoice table (recorded from signed snapshot
`90ade40aa63a54b62012e89a820277dc56eddb5c`) differed from the original only in the
retired invoice and credit bodies, so it was removed with them. The triage
inventory checks the bilingual service fields against their own reference
and verifies their placement between currency and scope in the operator form.
The monthly terms instruction has its own exact EN/DA reference immediately
following the field. The oracle checks its accessible association and visibility
before comparing the field with the historical form. The draft cases have no
saved catalogue price. The oracle verifies that both price descriptions are
empty before projecting those inputs to the frozen form. The offer template
tests separately verify the visible hints and their accessible associations
when the saved catalogue price is present.
After that check, the rest of each triage document must match its original
reference. Missing or malformed references fail without fallback.
Validation never generates its own expected values from the application renderer.

Ordinary request validation retains all 38 states. The 12 new/invalid forms
(three original categories in both languages) use the independently authored
complete main-document expectation in `other_requests_reference_test.go`. It
spells out the four options, selected value, case-by-case assessment, native
form controls, text limits, privacy guidance and return links. The two
ordinary current-acceptance references show the project title and accepted
version above the original request. A before-and-after render confirmed those
two bodies were the only differences across all 38 documents, with identical
frames. The other 24 bodies retain their original references. Validation uses
the recorded expectations. Missing, truncated or malformed ordinary tables
fail closed. Task mode always retains all
original body references and the current frame references, and rejects the
newer ordinary forms.
Mutation controls reject absent/incorrect options, selection, assessment text
and its accessible association; the separate Other-request HTTP tests cover
its receipt and operator views. This does not renew the retired comparison.

The request and checkout redesign (#1348) updates the independent bilingual form
reference for the request breadcrumb, field groups and optional hosting and
add-ons disclosure. The two offer-review references record the labelled offer
panel, version and confirmation action. The shared frames, other request
states and historical task references retain their previous expectations.

Eight ordinary shared-offer references place the versioned proposal before
the original request in English and Danish. Each new expectation moves the
complete proposal section in an existing baseline document. The comparison
covers all 38 ordinary request states.

### Billing details on the contact page (2026-12-23, #1651)

The contact form has a billing section directly before its save button. An
independently written English and Danish reference in
`contact_billing_reference_test.go` checks its exact fields, labels, help and
placement. The rest of each contact page is then compared with its frozen
reference, which did not change. Controls reject a hidden, disabled, renamed or
unlabelled field.

### Pace on the request form (2026-12-23)

The independent bilingual form reference records that Pace starts, and costs
money, only from the 1st of the month after the project is complete. No other part of the request form changed.

## Historical comparison boundary

The test-only `-contact-maintenance-task` option selects the frozen original
expectations, not an application flag or a renewed experiment. Its registered
literal name hint and complete descendants remain checked.

[ADR 0014](../docs/adr/0014-private-contact-renderer-experiment.md),
[ADR 0015](../docs/adr/0015-private-contact-comparator-amendment.md),
[ADR 0016](../docs/adr/0016-contact-maintenance-early-rejection.md) and
[ADR 0017](../docs/adr/0017-retain-go-private-presentation.md) retain the immutable
plans, input identities and narrow candidate rejection. The
[frozen harness procedure](https://github.com/devantler-tech/business-site/blob/ca957e59b5df5d8e8a32a398bdb1acdd77ce9a4a/server/CONTACT-MAINTENANCE.md)
identifies the historical two-file overlay, independent expectation construction
and compiled-body exercise. That archived source, not the maintained ordinary
suite, is the comparison harness.

The offline input and report readers retain their own closed, private evidence
contracts. Neither is a completed collector. Unperformed timing, RSS, clean-build,
holdout and same-state recovery measurements remain unperformed, not successful.
The candidate's source-file-count failure is not a universal framework verdict.
No customer, identity, payment or deployment decision is enabled by this inventory.

## Agent rules

What a change to this area must preserve. [AGENTS.md](AGENTS.md#area-rules) indexes the other areas
and the rules every area shares.

The shared test-only maintenance inventory preserves the 98 original Go documents of the
screens that still exist; #117 and #120 retired the 22 invoice and credit documents with
their screens.
The separate work-review inventory adds 18 actual EN/DA documents with explicit
state, native-form and evidence expectations; retain both inventories.
Keep its explicit task option separate from ordinary source checks; preserve
all four remaining families, both languages, complete counts and negative controls. Markup
inventory is not authenticated/browser proof or a completed comparison.

### Operator project tabs (2026-12-30, #2187)

The 24 ordinary triage bodies now distinguish the inbox from a project.
The project starts with a single action. Its request, work, offer and payment
panes retain fragment destinations. The draft check verifies the version
target and both links before checking the existing status and schedule.

The baseline was main at `9d0c5c7ead581da43578c217a9f87615d0014d02`.
A separate parsed comparison of both languages matched all 20 form targets,
418 fields, options and buttons and 152 label associations. Only freshly
issued, correctly shaped submission keys were normalized in that comparison.
The complete ordinary bodies have new fixed references. The historical task,
frame, billing and contact references are unchanged.

### Customer Home and project (2026-12-30, #2187)

The four ordinary Home documents cover English and Danish with requests
available and unavailable. In the two available views the guidance now
points to **Projects** or **Projekter**. The independent main document in
`client_home_test.go` checks the exact sentence and the original form,
workspace, ordering notice and return link.

Compared with `9d0c5c7ead581da43578c217a9f87615d0014d02`, the 38 ordinary
request documents differed only in whitespace. The template trims those
extra line breaks. The frozen frame and request references stay intact.
Ordered projects are covered separately by the bilingual Home, project
and keyboard tests, including the link to the payment section and the
separate choice to review an ending.

# Private draft proposals

An authorized operator can prepare immutable scope and price versions for an
existing project request. The private request-detail page shows complete history
and a native English/Danish form. A draft is **not accepted or approved for work**;
unshared versions remain private to the operator.

## Generated drafts

Following [ADR 0030](../docs/adr/0030-numina-first-billing.md), a request for a website,
web app or integration opens **Prepare offer** with a draft in the page language.
The form fills in the scope, deliverables, terms and VAT-inclusive starting prices from
the published catalogue. It shows reference prices for eligible requested add-ons
and the one-time and monthly catalogue totals if the customer selects them all.
These reference totals include VAT and exclude discounts. Only the editable
prices are saved as the offer's base prices.

When the hosting choice is open, the monthly price explains that the catalogue
suggestion includes hosting. The operator can adjust the draft, choose **Save private
draft**, then share that exact version for review. The request header links back to a shareable
private draft when an operator returns. Use **Edit offer** once a version has been saved.
The form can start from an available agent draft or a saved version. For custom work
outside the catalogue, the maintainer reviews
and approves the agent's draft before it reaches the customer. See [Billing](BILLING.md#launch-discount)
for how the checkout applies the launch discount.

A price below the offer's catalogue starting price is an agreed discount. The customer sees
the normal price and the discount on the shared offer, before ordering and on the receipt.
The one-time and monthly prices are compared separately. A one-time price of 0 DKK is a
full discount; a monthly price of 0 DKK means a quote without hosting, so it shows no
discount. A consultation shows none either. A price at or above the catalogue price shows
no comparison. An offer without a catalogue
reference never claims a discount. The editor cannot remove the reference once a request for a
catalogue product has it.

The server copy of the offerings is `internal/identity/offerings.json`.
`scripts/proposal-offerings.test.mjs` checks it against the public site's offer copy
and prices. `TestProposalEditorStartsWithEditableCatalogueOrSavedDraft` checks the
editor in both languages. Draft generation uses the same `portal-proposals` gate as
the editor. The Numina quote integration depends on offer creation in its API
(Numina-Technologies/mcp#14).

## Release boundary

The OpenFeature gates `portal-identity`, `portal-requests`, `portal-triage` and
independently false-default `portal-proposals` must be on. Missing, wrong-type
or error evaluations deny preparation. Closing the proposal flag hides history
and the editor. The production provider reads `PORTAL_PROPOSALS_FLAG` separately
from the identity, request and inbox settings. [#65](https://github.com/devantler-tech/business-site/issues/65)
tracks the proposal flag's retirement review.

## Prepare and compare

In an already configured synthetic fixture, sign in as its operator, open the
inbox and choose a request. Enter scope and deliverables (1,200 Unicode code points
each), whole-DKK one-time and monthly prices, and separate terms (600 code points
each). Each price allows zero to 10,000,000 DKK and persists as integer minor
units, never floating point. Final tax and contractual terms require separate review.
Typed appointment drafts also record the duration in whole minutes and separate
English and Danish appointment terms, each limited to 2,000 Unicode code points. A hosted offer can include an English and Danish processing schedule, limited to 2,000 code points each. Both texts belong to that saved offer version.

Sharing or accepting an offer with a monthly price requires both, except in the company's own workspace; a draft can be saved without them. If an offer was shared before this rule, the customer sees that Devantler Tech has to finish it, and the inbox lists it as "Update the offer".

Start from the per-offer templates in
`processing-schedules/` (website, web app, web service): fill the fields in braces, delete the
optional lines that do not apply, and paste each language. A test keeps every template and the
filled sample within the limit.

If an input needs correcting, the editor keeps the unsaved entries and links to
the field to check. The original request and draft versions still apply.
Saving returns to that request with every prior snapshot unchanged, latest first.
The original request submission time and inbox position are preserved. The complete
history holds at most 50 versions; preparation closes at that limit. Conflicts
direct the operator to reopen the request and compare versions, never overwrite
them. Storage failure returns unavailable, not an empty successful history.

## Persistence and authority

POST `/portal/operator/requests/{id}/proposals` prepares a draft. Current
server-owned operator membership authorizes the actual request/client. Browser
roles, owners, email and groups grant no authority. Native CSRF, fixed Host/Origin,
session expiry and no-store apply. The proposal form has a 98,304-byte URL-encoded
body limit so the permitted Unicode text fits with the other form fields. Other
forms have their own limits. Text renders inert and escaped.

Operator detail pages finish optional proposal and sharing checks before reading
private records, including disabled or unavailable evaluations. Each enabled
reader independently checks current operator access. These are final read
checkpoints, not an atomic guarantee against a later change or a way to retract
data already received.

Transactions serialize per request without UPDATE authority on immutable intake.
Expected version rejects stale writes. A request-scoped opaque retry key binds
normalized content and the original operator: an identical retry returns its
original version after newer revisions or process reconnect. Changed content
conflicts. Membership stays locked through commit; gates and expiry are rechecked.

A separate migration role applies checksummed v6 after unchanged v1–v5. The runtime
requires SELECT/INSERT on `portal_proposals`, but no direct, inherited or assumable
UPDATE/DELETE/TRUNCATE. Fixture-only TRUNCATE is not a production grant. Explicit
query scoping is not a database RLS claim.

## Verification and exclusions

Use the complete [disposable database suite](README.md#actual-database-tests)
and native quality/package checks. Controls cover history/reconnect, concurrency,
retries, client denial, gate and authority closure, storage errors, hostile text,
migrations and restricted startup. The bounded `portalvisual` fixture enables
four gates only for fictional local interaction.

Tax calculation, invoices, funds, worker claims,
agent execution and API/MCP endpoints are absent. Business-site#19/#21 and
monorepo#3936/#3939 retain real-data, privacy,
identity and deployment prerequisites. A source merge or container is not portal
activation or legal compliance.

## Explicit client review and withdrawal

The independently false-default `portal-proposal-sharing` SDK decision additionally
requires all four gates above. The production provider reads
`PORTAL_PROPOSAL_SHARING_FLAG` separately. [#78](https://github.com/devantler-tech/business-site/issues/78)
tracks its retirement review.

With sharing enabled in a fictional fixture, the operator chooses **Share version
N for review**. The intended current client sees that exact immutable version on
their existing request receipt, in English or Danish. Saving another draft does
not release it. Sharing another version replaces the visible selection. Withdrawal
hides it from future reads without falling back to a previously shared version;
it cannot retract copies already seen or saved. A withdrawn version cannot be
shared again: prepare a new version if the proposal should be offered for review again.
Exact acceptance has a separate gate. [Billing](BILLING.md) covers the order flow.

POST `/portal/operator/requests/{id}/proposal-visibility` accepts only a share or
withdraw decision, an exact version, the expected latest draft/event and an opaque
retry key. It retains native CSRF, fixed Host/Origin, session expiry and no-store,
with the ordinary 8,192-byte form bound. The append-only v7 decision ledger follows
unchanged v1–v6 migrations. The runtime requires SELECT/INSERT only on
`portal_proposal_visibility`, with direct and assumable mutation grants refused.

Decisions and draft revisions use the same per-request transaction lock. Current
operator membership stays locked through commit; SDK gates and expiry are checked
again. Retries bind the original actor and decision and never reapply a withdrawn
selection. At most one share and one withdrawal per version bound the complete
history at 100 events, preserving room to withdraw the final shared version.
Client reads bind the server-owned request/client and recheck current membership,
client binding, expiry and gates after the query. Independent gate evaluations
precede the final membership read; SQL completion also checks expiry and
cancellation before releasing data. Operator visibility history retains current
operator authority without requiring a fixed operator client workspace. Authorized
clients with no shared version still receive an empty result. These are bounded
authorization checkpoints, not atomic wire-time revocation. Missing storage is unavailable,
never an empty successful result. Neither retry keys, operator attribution nor
unshared history is returned to clients or allowed in public build artifacts.

The synthetic `portalvisual` gateway enables all five gates for manual review;
its fixed `/fixture/client` and `/fixture/operator` actor selectors are test-only,
not authentication. This adds no real customer activation, payment,
agent execution or API/MCP endpoint.

## Exact client review and acceptance

The independently false-default `portal-proposal-acceptance` decision requires all
five proposal-sharing gates. The production provider reads `PORTAL_PROPOSAL_ACCEPTANCE_FLAG`
separately. [#106](https://github.com/devantler-tech/business-site/issues/106) tracks its
retirement review. Legal launch and paid-work approval have their own acceptance criteria.

On their own private receipt, a currently authorized client chooses **Review before
accepting**, reads the exact shared scope, deliverables, integer DKK prices and
separate terms, then explicitly confirms that version. English/Danish native
forms, CSRF, fixed Host/Origin, session expiry and no-store remain mandatory.
No new contractual, consumer, tax or cancellation promises are invented.

POST `/portal/requests/{id}/proposal-review` creates or reuses one short-lived
server context for that request/client/issuer/subject. It copies the current draft,
share event and a canonical typed-content SHA256 binding, and uses the existing
opaque random-token primitive. Matching reuse never extends its original deadline;
rotation after expiry or a state change invalidates the old context. There is no
custom signed browser payload or session write on GET that could revive logged-out
authority. The context alone never grants access or proves a legal signature.

POST `/portal/requests/{id}/proposal-acceptance` accepts only the context key,
explicit confirmation, language and CSRF; unknown or duplicate fields fail. It
shares the operator writers' per-request advisory lock but independently locks
current client membership and scopes the actual request. The context must match
the latest explicit share in event, version and content, and it must be unexpired.
Private drafts leave that share in effect. Sharing another version or withdrawing
the offer invalidates the earlier context. Gates, principal/context expiry and cancellation
are checked after waits and before commit. Display SDK waits precede final current
membership SQL, rather than releasing a previously read client's data afterward.
These checkpoints are not atomic wire-time revocation or cancellation of an already
running request by logout.

Checksummed v9 preserves unchanged v1–v8. `portal_proposal_reviews` is mutable,
bounded ephemeral presentation state with SELECT/INSERT/UPDATE, never DELETE or
TRUNCATE runtime access. `portal_proposal_acceptances` is an append-only audited
ledger with SELECT/INSERT only, including inherited/assumable mutation refusal.
Receipts copy bindings and refer only to immutable requests/proposals, not mutable
contexts. One request/client/version can have one acceptance. An original actor/key
retry returns its original receipt after current access checks, including reconnect,
but cannot append or accept a replacement proposal. Historical receipt text and
prices remain available when the proposal is replaced or withdrawn; that historical
decision is not current-scope authorization.

Acceptance does not approve a payment, invoice, credited funds, order or worker
execution. The selected portal-owned queue/API/MCP remains separate under #20.
Privacy/retention and real consumer/legal review remain launch conditions under
issues #19/#21 and monorepo#3936/#3939. Included hosting maintenance cannot be forced into
a new feature purchase. Synthetic database/browser proof is not customer activation.

### Optional decline feedback

The independently default-off `portal-proposal-decline-feedback` gate uses
`PORTAL_PROPOSAL_DECLINE_FEEDBACK_FLAG`. It enables the optional question in the
customer's decline form and lets human operators see saved reasons on request
details and counts from the last 12 months in the inbox.

Customers can decline without an answer. While feedback is off, a listed answer
sent from an older form is discarded and the decline still takes effect.
The original customer can still download their saved reason in the private
decline receipt. Deleting a decline also deletes its reason.

### Operator acceptance view

The same acceptance gate additionally exposes bounded receipts on the existing
operator request detail. Before editing drafts, the operator can inspect each
receipt's immutable ID, version, share event, recorded UTC time and exact accepted
scope, deliverables, DKK amounts and separate terms. Native English/Danish
disclosures distinguish current, historical and no recorded acceptance. Payment
and permission to start work remain unverified; there is no second approval action.

The reader derives the client from the stored request under the same per-request
lock as draft, sharing and consent decisions. It locks current operator membership
through completion, independently of the unchanged client-only authorization path.
It rechecks SDK readiness, expiry and cancellation before returning data. Optional
acceptance evaluations, including false/error results, finish before any private
detail read. These are bounded read checkpoints, not wire-time revocation.

A replacement share or a withdrawal makes previous consent historical.
It never changes the original receipt or intake order. A later exact acceptance
appears first; at most 50 version-bound receipts are read. Missing consent is an
honest empty state, while failed storage returns unavailable. Reconnect retains
receipt identity and time.

## Email when an offer is shared

Sharing an offer, or a new version of it, queues one email in the same transaction
(`portal_offer_mails`, migration v112). The email says that the offer is ready or updated and links to the
request; it holds nothing from the offer or the request. It uses the language the request was
written in, and Danish for requests from before v112. It goes to the saved contact address, or
to the verified address the customer signs in with when none is saved. The mail worker described in
[BILLING.md](BILLING.md#emails) sends it.

A definite failure is tried again after one minute, later up to one hour. An uncertain attempt is
never repeated. An email that no longer helps is not sent: the offer was withdrawn, replaced or
answered, the request or workspace was closed, nobody has access, or three days have passed.
The operator's page says whether the customer was emailed, and asks the operator to write when not.
A failed email never blocks sharing. A portal without a mail sender queues nothing.

## Agent rules

What a change to this area must preserve. [AGENTS.md](AGENTS.md#area-rules) indexes the other areas
and the rules every area shares.

Operator draft preparation and history additionally require false-default
`portal-proposals`; its retirement review is business-site#65, due 12 November 2026.
Proposals append immutable versions, require expected-version
and content-bound retry keys, and retain original intake order. Grant their table
SELECT/INSERT only, never UPDATE/DELETE/TRUNCATE or schema ownership. A draft is
not a dispatched offer, agreement, payment or work authorization. Keep credited
funds, worker claims and API/MCP execution separate from draft preparation.
Generated drafts (#552) come from `internal/identity/offerings.json` and post the
ordinary proposal form; keep that file equal to the public offer copy and prices
(`scripts/proposal-offerings.test.mjs`).
Every generated offer for a new project ends with `projectStop`: what the customer gets, and pays, if we
have to stop early. An application that already runs has no project to stop, so its offer leaves it out.
Before sharing, the operator page points out an offer with hosting that lacks the `hostingEnd`
text in that file. It is a reminder, never a hold.

Explicit sharing/withdrawal additionally requires false-default
`portal-proposal-sharing`; review retirement under business-site#78 by 13 November 2026. Its append-only v7 ledger follows unchanged v1–v6. Client reads expose only
the latest explicitly shared version of their own request, never draft history
or retry/actor metadata. Withdrawal hides future reads without restoring an older
version. Keep the same per-request writer lock, current membership rechecks,
content/actor-bound retries and SELECT/INSERT-only immutable history permissions.
Ordering remains absent. Exact client consent additionally
requires independent false-default `portal-proposal-acceptance`, with release-gate
review business-site#106 due 14 November 2026. Explicit native POST review creates
a short, actor/request/client/content/version/event-bound context, never a session
write on GET. v9 follows unchanged v1–v8. Review contexts alone may be updated;
their bounded row does not own consent history. Acceptance receipts copy immutable
bindings with SELECT/INSERT-only runtime authority and no FK to mutable contexts.
Shared key/event/hash domains retain column NOT NULL constraints; migration
completeness checks their ownership and base types. Refuse direct or assumable
runtime domain ownership, which could weaken those validation constraints.
Share only the request lock, never the operator writer's authorization helper.
Lock current client membership after that request lock and independently derive
request ownership. Recheck gates/expiry/cancellation before commit. Final display
SDK waits precede the final membership SQL checkpoint.
Optional client and operator detail-display SDK evaluations, including false/error
outcomes, precede all private reads; the readers retain their independent
authorization checkpoints.
Original actor-bound retries return historical receipts, not consent to later scope.
New unshared drafts remain
readable only through the old shared snapshot and are never acceptable or exposed.
Production capability configuration grants neither credited funds nor worker eligibility.

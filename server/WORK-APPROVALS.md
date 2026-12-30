# Private work decisions

This internal service records a decision against an exact current agreement
and the order's funding from [portal billing](BILLING.md)
(ADR 0030, decision 6; #268). It replaced the retired invoice-record and
bank-credit evidence (#117, #120). Its default-off operator
screen uses the retained Go frame and native forms; it has no client decision
form, worker, queue or MCP adapter. The human-only
[eligibility reader](WORK-ELIGIBILITY.md) observes service prerequisites without
granting execution. This foundation does not activate the portal,
start work, collect money or create a monthly entitlement. Operator review is
tracked in [#267](https://github.com/devantler-tech/business-site/issues/267)
under [#138](https://github.com/devantler-tech/business-site/issues/138).
The portal-owned work queue is tracked in [#20](https://github.com/devantler-tech/business-site/issues/20).

## One approval for the project

Sharing a software offer from the maintainer's own account approves that
exact project (#2198). The customer still has to order that version and pay
the first charge. The order and its payment must match the accepted prices,
including any add-ons, launch discount and VAT treatment recorded at checkout.
Internal orders, historical offers without the original sharing record and
appointments stay on their existing paths.

The portal uses the configured broker and the sole account in
`PORTAL_OPERATOR_SUBJECTS`. With no account or more than one, it cannot
identify the maintainer. The recorded share must carry that operator's
original membership in the company workspace. Every claim and renewal checks
the grant and both original memberships again.

The first successful claim records the share, its evidence, the software
fulfillment and the selected approval in the same transaction as the lease.
The [eligibility reader](WORK-ELIGIBILITY.md) can report the project earlier
without writing any of them. A project approval has no deadline. The usual
turn and lease limits still apply. A hold stops further work. Completion,
cancellation, withdrawal, refund, dispute, a different agreement or loss of
access also stops work. The queue checks again before the next window.

An existing selection always takes precedence. Clearing it or revoking a
decision cannot give a share another turn as a new approval. An explicit
operator decision, including one made before this change, keeps its original
deadline and history. The operator can still review, replace or revoke it.

## Exact evidence and lifetime

A prepared review is only a content hash, the acceptance and order and a
current-generation comparison token. It is not a persisted approval and grants
no authority. A fresh decision independently reconstructs the same evidence
inside the request transaction:

- Current shared proposal version, visibility event, content and exact client
  acceptance, without manufacturing new client consent.
- The client's order for that acceptance, with its collection path and agreed
  prices. Invoice and card orders require the first charge for the exact agreed
  amount, with net and VAT. The charge must be settled and free of reversals. An
  order with only a monthly card payment uses the first recorded monthly charge
  on or after the agreed start month, since card setup may move the first charge
  to a later month. A later renewal cannot replace a reversed first charge. An
  internal order instead binds the approval to the same order and the
  migration-owned workspace grant. It records zero due and creates no charge.
  A failed funding read makes the order ineligible.
- When work may start: the client asked for an early start when ordering, or the
  applicable withdrawal period has ended (Consumer Contracts Act, sections 18 and 19).
  Without proof of receipt of the written withdrawal information, customer orders use
  the statutory outer limit.
  PostgreSQL supplies the time for this check. If the time cannot be read,
  eligibility is unavailable. A withdrawn order never funds work.
- Exact client acceptor and original operator identities, workspaces and
  database-owned membership incarnations. The current viewing operator is
  independently authorized; a different authorized operator may review a
  decision without changing its original actor. The client-work queue has no viewer:
  the original operator stands in for one, and losing that membership ends the decision.

The evidence normalizes timestamps to UTC before hashing. Historical
unclassified proposals retain format 2. A typed software approval uses format 3
to bind the software classification and the exact accepted quote hash. It
checks that the acceptor still has the original membership incarnation. The
same transaction records the permanent software fulfillment and its order
binding. Retries and later approvals keep this binding. Execution still needs its
own current approval and delivery checks. The private evidence must stay out
of logs and public output.
Format 4 binds the internal workspace and zero amount due to the order and
accepted quote, while preserving the original formats for paid orders.
Changes to the agreement, the order, the funding charge (its state, amounts,
payment reference or a reversal) or the bound memberships invalidate the existing approval even when totals or current
membership values later return to their earlier values.

The database assigns the decision time after locking and feature evaluation.
An explicit operator decision expires exactly 168 elapsed hours later.
Validity ends at the deadline: it requires database time strictly before expiry,
including after the final SDK wait. Principal expiry, cancellation or closed
release decisions prevent commit or release of a valid result.

Membership restoration never revives a prior approval. For a historical
unclassified proposal, a new operator review can use the existing exact client
consent once the same acceptor and an eligible operator regain current access.
A typed software approval requires the acceptor's original membership
incarnation throughout. Restoring access under a new incarnation leaves that
acceptance ineligible for both its previous approval and a fresh approval.

## Immutable history and current selection

Migration v14 follows unchanged v1–v13. Immutable approvals and terminal
revocations/supersessions are separate from one confined current pointer per
request. Composite foreign keys bind request, client, invoice and agreement.
Migration v19 rebinds every new approval to its order and funding charge, whose
request, client, acceptance and exact amounts composite foreign keys bind; earlier
rows keep their invoice binding, and no row may have both or neither.
The request lock comes before deterministic issuer/subject membership locks;
membership writers never acquire request locks. Locks survive the transaction's
final release checks.

A new decision atomically supersedes the prior selection permanently and advances the
generation. A matching retry returns its original actor/content-bound receipt
without extending expiry or moving the pointer. Concurrent distinct decisions
against one generation conflict; identical retries share a receipt.
Revocation appends terminal evidence and clears only the expected selection.
It still requires current operator access and its independent release gate,
but not valid old funds, sharing or client access. A stale revocation cannot
clear a newer decision. No reader falls back to a superseded approval.
An empty current selection means no selected approval, not no historical work.

## Native operator review

`GET /portal/operator/requests/{id}/work-review` shows the domain's current,
paused, expired or absent selection and descending history, with at most twenty
decisions per page. The cursor binds original database time and receipt ID at
microsecond precision, including equal-time ties. Read/scan failures are unavailable,
never successful empty history. Historical terminal receipts are never a fallback.

`?review=funding` opens a fresh candidate review, not an assertion that an
earlier selected approval is still valid. It shows the exact accepted scope,
deliverables, one-time/monthly amounts and terms, the order and its collection
path, and either the paid charge or the internal funding and amount due. The candidate
and comparison identity are captured under the same request lock. Its native
`POST .../work-approvals` reconstructs the evidence and checks generation before
recording a decision. A separate `POST .../work-revocations` clears only the
expected selected decision. GET/HEAD never write authority or review contexts.

Both actions use existing domain operations and actor/content-bound retries.
Revocation does not need positive old funding, current client consent, the former
approver's membership or an unexpired old deadline. No grant changes are needed. The UI does not calculate eligibility from localized labels or totals.

The whole frame is buffered. A real maintained SCS store/codec snapshot is captured
before acquiring a work transaction; it is only comparison material. After the last
SDK wait, final SQL on that transaction binds the exact original durable session
bytes/token, database expiry and current original operator workspace/role. It
does not replace the request's original principal or deadline with a new identity.
Changed/deleted durable data fails that check. Request/membership locks protect
evidence until commit; final expiry, cancellation and SDK-state checks still apply.
No second pool connection is acquired while a work transaction is held, including
when the configured pool permits only one connection. Contact retains its existing
post-SDK maintained-store capture and final SQL check.

Grant SELECT/INSERT on all three new relations, and UPDATE only on
`portal_work_current.approval_id` and `generation`. Do not grant pointer-key
updates, DELETE, TRUNCATE, trigger/maintenance/reference privileges, delegation
or ownership, directly or through assumable roles. The normal web constructor
refuses incomplete or excessive grants. The separate migration executable
requires ownership of all managed relations, including these three.

## Release and verification

The independent false-default `portal-work-approvals` decision has its own production
setting, `PORTAL_WORK_APPROVALS_FLAG`, off unless set
([README.md](README.md#explicit-production-identity-profile)). Review retirement under
[#268](https://github.com/devantler-tech/business-site/issues/268) by
20 November 2026. Approval reads/writes also require the existing identity,
request, triage, proposal, sharing and acceptance gates.
Revocation deliberately requires only identity, request, triage and approval
gates, so invalid old evidence cannot trap an approval.

Run the full restricted-role PostgreSQL race suite, compiled migration ownership
controls, default Go quality checks and normal package validation in
[README.md](README.md#build-and-run-the-combined-package). Fixtures are fictional,
disposable and use no real payment, customer or bank connection. Passing source
tests and a merged foundation are not deployed identity, recovery, legal
clearance or permission for an agent to execute client work. The eighteen new
EN/DA work documents have explicit state/form/fact expectations and common-frame
and method-aware link controls. The 98 original document/body references that remain
after the invoice and credit screens were retired are unchanged; they are not regenerated from the new renderer.

## Agent rules

What a change to this area must preserve. [AGENTS.md](AGENTS.md#area-rules) indexes the other areas
and the rules every area shares.

The external invoice-record and bank-credit evidence modules (#117, #120) are
retired by ADR 0030: Numina is the record for invoices and bank payments. Their
v10–v12 tables stay as historical schema, nothing in the portal writes them, and
earlier work approvals still reference them. New invoice and card approvals
bind the order's funding charge instead; internal approvals bind the order and its
migration-owned workspace grant and create no charge (#268, migration v19,
`WORK-APPROVALS.md`). Their former gates `portal-invoices` and
`portal-credit-reconciliation` no longer exist. Test fixtures in
`retired_evidence_fixture_test.go` seed that historical evidence for migration-history tests.

v14 appends immutable work approvals and terminal revocations plus a confined
current selection after unchanged v1–v13. Keep exact
agreement, complete invoice/funding evidence, both original membership incarnations,
exclusive database expiry at 168 elapsed hours for explicit decisions and
actor/content-bound retries. Only the exact share bound by v155 has no deadline.
Restored membership requires a fresh operator decision, not invented client
consent. Superseded, revoked or expired decisions never revive. Runtime permission
is SELECT/INSERT plus UPDATE only on the pointer's selection and generation,
never its request/client keys or immutable history. The independent false-default
`portal-work-approvals` flag has its own production setting, off unless set; review
retirement under business-site#268 by 20 November 2026. The operator review UI reuses this domain
policy and keeps revocation available after old funding, consent, membership or
expiry is invalid. Buffer the frame and bind exact original durable session bytes,
database expiry and current operator workspace/role after the last SDK wait, under
the request transaction. Capture the maintained store/codec snapshot before taking
that transaction, avoiding a second connection while one is held; the snapshot
alone is never authority. No worker/API/MCP or production activation is added.

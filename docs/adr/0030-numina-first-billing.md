# Numina-first billing, with Stripe as the card gateway

- Status: Accepted, 2026-11-13 (maintainer direction)
- Scope: #21, #549, #117, #120, #154 and the proposal work (#65, #78, #106); work
  approvals (#268); the business bookkeeping epic devantler-tech/monorepo#4994

## Context

The portal's billing pieces are merged source code behind default-off gates, and
none is deployed. Today:

- the operator writes proposal versions by hand ([`server/PROPOSALS.md`](../../server/PROPOSALS.md));
- invoices issued elsewhere are recorded ([`server/INVOICES.md`](https://github.com/devantler-tech/business-site/blob/303e366d26a1a58d87d7574541c065ccc560f14c/server/INVOICES.md));
- bank credits are recorded manually ([`server/CREDITS.md`](https://github.com/devantler-tech/business-site/blob/303e366d26a1a58d87d7574541c065ccc560f14c/server/CREDITS.md));
- a work approval needs a fully credited invoice record ([`server/WORK-APPROVALS.md`](../../server/WORK-APPROVALS.md)).

No payment, checkout or subscription code exists.

Numina is the business's registered bookkeeping system. It holds the bank
connection, matches payments from the bank feed and has a native Stripe
integration. Production Stripe is activated. The maintainer asked to integrate
with Numina wherever it can do the work, instead of building bespoke billing.
He does not want to write quotes; they should be generated, and accepting
them stays in the portal.

Numina's public API, read on 2026-11-13 from `developers.numina.app/openapi.json`:

- **Invoices:** create, book, send by email (up to five addresses), credit and
  download as PDF. Create, credit and send accept an idempotency key. Lines are
  free text.
- **Contacts and products:** full API support. A contact's `e_invoice_number`
  and `e_invoice_scheme` (CVR or GLN) route EAN/OIOUBL/Peppol delivery through
  NemHandel.
- **Payments:** matched from the bank feed. An invoice exposes `payment_state`
  and `outstanding_balance`.
- **Offers (quotes):** read-only. They are created in the Numina UI.
- **Not in the API:** subscriptions and reminders, which are UI only. There are
  no webhooks, payment links or customer portal.

## Decision

1. **One collection path per order, chosen by the customer when accepting.** An
   order never has both a Numina invoice and a Stripe charge, so nothing is
   booked twice. The risk is real:
   [Numina-Technologies/mcp#4](https://github.com/Numina-Technologies/mcp/issues/4)
   reports that the `numina-stripe` booking skill books a Stripe payout as new
   sales even when that revenue was already invoiced in Numina.
   - **Invoice (default; bank transfer).** On acceptance the portal
     creates or updates the customer's Numina contact. It then creates, books and
     sends the invoice through the API. Each invoice has a durable identity: the
     order and its billing period, with the acceptance invoice as the first
     period. The portal records that identity before the call, uses it as the
     idempotency key and writes it into the invoice `memo`. Numina's spec states
     no retention window for keys, so before retrying a creation whose result is
     unknown, the portal lists the contact's invoices for that period and creates
     one only when none carries the identity. The order is funded when Numina
     reports the invoice settled: `payment_state` is `paid`, nothing is
     outstanding, and its `settlement` shows it paid with money: nothing
     credited or written off, and for a DKK invoice exactly its total. Numina also reports a credited, written-off or
     reversed invoice as `paid` with nothing outstanding, so the portal holds
     that charge for the operator and never treats it as funding (#1514). Any
     other state, including `covered_by_unmatched_payments`, waits until the
     payment is matched in Numina. Numina has no webhooks, so the
     portal reads that state by polling. This is #549.
   - **Card or MobilePay.** Stripe Checkout takes one-off payments; a Stripe
     subscription takes monthly card payments. MobilePay is single-use only, so
     it is never offered for a subscription. Stripe issues the customer invoice and
     the portal emails it as the customer chooses (#1656).
     [Bookkeeper](https://github.com/devantler-tech/bookkeeper/issues/25) owns
     reconciliation from Stripe into Numina through the two APIs. The order is
     funded only by a signature-verified success event for its exact object: for
     Checkout, `checkout.session.completed` with `payment_status` `paid`, or
     `checkout.session.async_payment_succeeded`; for a subscription, `invoice.paid`
     for the invoice of that billing period. Failure and expiry events are signed
     too and never fund an order, and a browser return is never proof.
2. **Monthly hosting and retainers are billed in advance.** Each month is
   billed on the 1st for that month, due in 14 days. On the invoice path the
   portal creates that invoice itself, because Numina subscriptions have no API.
   A card subscription charges on the same day.
3. **Quotes are generated, not written.** The portal generates each proposal
   from the customer's request and the published offerings and VAT-inclusive
   prices (#154). For a request outside the published offerings, the Agentic
   Engineer drafts the scope and price from the request. The maintainer approves
   that draft before the quote reaches the customer, as for every client request.
   The customer accepts the exact version in the portal, as today.
4. **Numina is the target backend for quotes.** Its API cannot create offers
   yet, so the portal holds quotes until it can. The request for that API is
   [Numina-Technologies/mcp#14](https://github.com/Numina-Technologies/mcp/issues/14).
   When it ships, migrate quotes to Numina, keeping acceptance in the portal.
5. **Superseded and retired:** the external invoice records (`portal-invoices`,
   #117) and the bank-credit evidence ledger (`portal-credit-reconciliation`,
   #120). Neither was ever deployed. Numina is the bookkeeping record for
   both collection paths.
6. **Work approval keeps its rule and changes its evidence.** Paid work still
   needs an accepted version and settled funding, but the funding now comes from
   the order's one collection path (decision 1), not from the retired ledger. The
   approval still binds the accepted version and its exact net, VAT and payable
   amounts to one funding record: the Numina invoice for that order and period,
   or the Stripe Checkout Session or subscription invoice. The default-off
   work-approval gate stays off until it reads that evidence, under #268.
7. **Each collection path has one issuer.** Numina issues bank-transfer
   invoices. [Stripe Checkout](https://docs.stripe.com/api/checkout/sessions/create#create_checkout_session-invoice_creation)
   issues the invoice for a one-time card or MobilePay payment, and Stripe
   subscriptions issue the invoice for each monthly card payment. Bookkeeper
   uses those Stripe invoices and payment references to reconcile sales, fees
   and refunds in Numina. It matches payouts against the bank feed as transfers
   from Stripe clearing. See the [billing guide](../../server/BILLING.md#the-card-path-stripe).

### Amendment: the portal prepares the contact for both paths (2026-12-23, #1651)

Numina is the billing backend, so neither the operator nor an agent sets up a customer there.
The customer gives a billing country, address and optional CVR number in the portal. The portal
creates or completes the Numina contact for invoice orders and for card orders, and never
overwrites a country or CVR number already set in Numina. Customers outside Denmark and contacts
that cannot be matched safely still wait for the operator.

## Unchanged

- **#21 gates:** the legal, consumer, privacy and VAT gates still apply to every
  path. They include binding-order wording, withdrawal and cancellation rights,
  and recurring-payment consent.
- **Credentials:** live Stripe keys, the Stripe webhook signing secret and a
  Numina API key are created and stored by the maintainer in OpenBao. The Numina
  key's scopes are `invoices:write`, `invoices:book`, `invoices:read` and
  `contacts:write`. Credentials never appear in source, chat or public records.
- **Development:** uses Stripe test mode and a Numina sandbox company.

## Consequences

- **Removed:** two portal modules, and the manual credit entry that came with them.
- **Added:** two outbound integrations (Numina API, Stripe Checkout and
  subscriptions) and one inbound one (Stripe webhooks).
- **Polling:** invoice payments are seen only when the portal next polls Numina,
  not instantly.
- **Manual in Numina:** reminders (rykker) stay a Numina UI task.
- **Test limits:**
  - A Numina sandbox company supports booking and simulated settlement. Delivery
    by email or EAN requires a live company.
  - The portal sends invoices by email. For a customer who arranges EAN delivery
    before ordering, the operator sends the existing invoice through Numina and
    checks delivery there. [Numina invoice delivery contract](https://developers.numina.app/api/invoices/send-invoice)
- **Before opening the portal card path:** store the credentials above. Until
  Bookkeeper's Stripe-to-Numina reconciliation is in use, the operator drafts each
  payout in Numina from Stripe's records and matches it with the bank line.

## Alternatives

- **Keep the bespoke invoice and credit modules:** these duplicate Numina's
  invoices and bank matching, and leave a manual credit entry the maintainer
  does not want.
- **Stripe Invoicing for all orders:** gives a second invoice system beside the
  registered bookkeeping one, and its payment status is not bank-credit evidence.
- **Numina subscriptions for monthly hosting:** they have no API, so the portal
  could not create or follow them.

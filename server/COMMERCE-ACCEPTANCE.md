# Portal commerce acceptance

This is the execution checklist for [#21](https://github.com/devantler-tech/business-site/issues/21),
not a legal opinion or an activation receipt. Source tests, an HTTP 200, a published
image and a submitted SMTP message each prove only their own step. Record the
actual source revision, release/image, deployment, date and outcome for each gate
in the private acceptance record. Keep customer details, addresses, provider
identifiers and payment evidence out of public issues and logs.

## Before an acceptance run

- Use two isolated synthetic customers and a separate operator. Agent-driven
  orders, provider events and refunds use disposable databases and sandbox/test
  providers only. Real agreements, production invoices, charges and refunds need
  the human operator; this checklist authorizes none of them.
- Rebind current required CI, review, signed publication, successful migration,
  rollout and live health. Platform recovery and TLS must be verified before a
  deployed journey can count. Recheck the exact running revision afterwards.
- Retain the settled scope: invited private and business customers; the current
  approved VAT-inclusive offer; Numina invoices by default; Stripe for card and
  single-use Vipps, with monthly collection by card. Do not use historical
  issue text to replace [ADR 0030](../docs/adr/0030-numina-first-billing.md).
- Publish the reviewed add-on terms and listing together only when their
  coordinated release gates pass
  ([#891](https://github.com/devantler-tech/business-site/issues/891)). Confirm both
  languages, the three paces and their VAT-inclusive prices, the queue limit,
  one active Pace feature per customer, and per-add-on cancellation. Verify the
  proposal, order review and confirmation use the agreed offer. Check that the
  confirmation and download for a previously accepted order retain the original
  terms. Verify the delivery commitment for fixed-price projects and explain
  that Pace priority affects when work starts.
- Confirm the applicable customer/service category, pre-contract information,
  early-start wording, cancellation/withdrawal/refund rules and privacy/provider
  records with the accountable person. Existing decisions are not reopened by
  this checklist; unresolved legal interpretation is not an engineering verdict.

## Settings prepared for the deployment owner

Use the confined settings projection described in [README](README.md#explicit-production-identity-profile).
Identity and each capability are independent. Omitted values remain false.
The maintained provider's typed values are:

```json
{"defaultVariant":"on","variants":[{"name":"on","value":true}]}
```

```json
{"defaultVariant":"off","variants":[{"name":"off","value":false}]}
```

| Acceptance stage              | Explicit settings to assess                                                                            |
|-------------------------------|--------------------------------------------------------------------------------------------------------|
| Invited access                | `PORTAL_IDENTITY_PROFILE=production`, `PORTAL_IDENTITY_FLAG`; no staging lease                         |
| Contact confirmation          | `PORTAL_CONTACT_VERIFICATION_FLAG`                                                                     |
| Request/operator proposal     | `PORTAL_REQUESTS_FLAG`, `PORTAL_TRIAGE_FLAG`, `PORTAL_PROPOSALS_FLAG`                                  |
| Exact-version customer review | `PORTAL_PROPOSAL_SHARING_FLAG`, `PORTAL_PROPOSAL_ACCEPTANCE_FLAG`                                      |
| Default invoice order         | `PORTAL_INVOICE_BILLING_FLAG`; validated Numina configuration, complete terms, contact and SMTP sender |
| Card/Vipps order              | `PORTAL_CARD_BILLING_FLAG`; validated Stripe configuration, invoice tax rate and verified webhook      |
| Order from another EU country | `PORTAL_EU_SALES_FLAG` on top of card orders; a Stripe key that can write Customers; egress to VIES    |

These are preparation facts, not instructions to enable production. Preserve
independent work approval and worker execution gates. The work settings (#889) are off
unless set and are no part of this acceptance; worker execution has no setting. Leave
unassessed capabilities off. Provider secrets remain in their existing private
delivery path; never copy them into test fixtures or acceptance notes.

## Two-customer journey

1. **Access and isolation.** Receive the controlled invitation/sign-in mail and
   inspect its authentication results privately. Complete actual login, MFA,
   logout, recovery and revocation. Reject an uninvited identity and cross-client
   record reads/writes. A synthetic OIDC broker is source evidence only.
2. **Contact and request.** Each customer saves their own contact and submits a
   request. Verify stale contact edits and duplicate request submissions. Customer
   B cannot read customer A's profile, brief, proposal, agreement or payment.
3. **Proposal and acceptance.** The operator generates, reviews, saves and shares
   the quote. The customer reviews the exact scope, deliverables, VAT-inclusive
   prices and monthly terms, then accepts that version. A changed/withdrawn share
   must reject the old review; historical receipts remain unchanged.
4. **Binding order.** Read the complete terms and withdrawal form before the
   payment-obligation button. Exercise new-order refusal for missing contact,
   sender or terms and a stale/forged terms reference. Check that no order,
   launch place, invoice or checkout survives refusal. Confirm that acceptance of
   the terms and the express request to start work are unchecked on first render,
   and that the order button stays grey until both are checked. Submitting a paid
   project order without either must leave no order or billing effects. With both checked,
   verify that the request and withdrawal acknowledgment are recorded.
5. **Durable confirmation.** Receive the actual order email in the chosen
   language. It must contain the original acceptance/version, scope, deliverables,
   prices/add-ons, collection path, request to start work, withdrawal deadline and
   full terms/model form with the trader disclosure filled in. Save the received
   copy, change the source/contact in the disposable environment and retry: no
   replacement or duplicate confirmation may be created. Verify that the exact
   format-1 outbox record progresses from prepared to sender-accepted only
   after successful submission. A legacy link-only receipt, wrong agreement or
   changed body must remain unproven. Storage failure is a distinct refusal.
   The buyer can download that same confirmation from the request in the
   portal, including after ordering is turned off. Verify that another member
   of the same workspace and a customer in another workspace cannot download
   it. Revoking the buyer's access during the read must also withhold the file.
6. **Invoice path.** Against Numina's sandbox, verify one contact/invoice,
   booking/retry behavior, exact currency/amount/period reconciliation and no
   funding for a mismatch. Numina's sandbox cannot send invoice mail; record that
   limitation and leave actual invoice receipt to the human-controlled live gate.
7. **Card path.** Use Stripe test mode for one-time card/Vipps and a separate
   recurring card checkout. Verify the full VAT invoice, required billing details,
   signed event/customer/order/amount/currency/period binding, duplicate and
   out-of-order events, failed/expired checkout, refund and dispute controls.
   Browser return and `invoice.paid` alone are not payout or bank-credit proof.
8. **Withdrawal and ending.** Exercise the native withdrawal form, received
   withdrawal email, invoice/checkout stop, subscription cancellation and manual
   refund handoff. Repeat the withdrawal path with new intake paused using
   `PORTAL_ORDER_INTAKE_PAUSED_FLAG` and the existing billing settings. Check that
   a new proposal stays visible, its order form is hidden and submitting a form
   opened before the pause creates no order. Clear the pause and verify that the
   same proposal can be ordered. Exercise early-start completion and proportional
   settlement in controlled source fixtures. End hosting and one monthly add-on
   online. Check the final billed month and that a pace ends with its add-on.
9. **Retention and rights.** In disposable historical fixtures, run the actual
   retention command as the separate migration role. Verify the three-year
   former-client boundary, active/pending/shared-history exclusions and removal
   of portal records/outbox. Keep the separate five-year accounting retention
   and any justified legal hold distinct. Verify the human rights-request path.
10. **Close and hand off.** Restart with the relevant gates off and verify denial.
    Record remaining API/MCP worker authorization, progress and booking acceptance
    with their owners. Payment alone must never approve or start work. Close #21
    only when its applicable source, specialist and real-user-path gates pass.

## Source basis checked 16 November 2026

- **Law:** [Consumer Contracts Act](https://www.retsinformation.dk/eli/lta/2025/1184/pdf),
  sections 8, 12 and 13 cover pre-contract information, the payment-obligation
  order and durable confirmation; the service's withdrawal and cancellation
  rules must be assessed separately.
- **Authority practice:** [the Consumer Ombudsman's published position](https://forbrugerombudsmanden.dk/find-sager/sager/markedsfoeringsloven/sager-efter-markedsfoeringsloven/ehandel/kopi-af-samtykke-paa-et-varigt-medium)
  discusses why a link to website information is not itself a durable copy.
- **Provider capability:** [Stripe Vipps (formerly MobilePay)](https://docs.stripe.com/payments/mobilepay)
  is single-use and does not support recurring payments. Verify the actual
  account's capability and existing approvals before any human-controlled live use.

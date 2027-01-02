# Portal billing

[ADR 0030](../docs/adr/0030-numina-first-billing.md) decides how the portal collects money:
Numina, the registered bookkeeping system, issues invoices and matches bank payments, and
Stripe only collects cards. Customer payment gates default to off and require
explicit production settings and the separate reviewed activation under #21.

## Company test payments

Operators enter the company workspace, submit requests and review offers with
their ordinary login. New company orders on the production portal require Stripe
test checkout. Pause checkout by leaving `PORTAL_COMPANY_STRIPE_TEST_FLAG` off.
Company workspace access stays available if checkout is paused or its sandbox
settings are incomplete or invalid.

Use the company sandbox's restricted test API key, test-mode webhook signing
secret, and inclusive 25% Danish VAT tax rate. The settings are
`PORTAL_COMPANY_STRIPE_KEY_FILE`, `PORTAL_COMPANY_STRIPE_WEBHOOK_SECRET_FILE` and
`PORTAL_COMPANY_STRIPE_TAX_RATE`. In Stripe Test mode, create a Snapshot webhook
for Your account with API version `2026-11-18.endive`. The portal's
`/stripe/company-test-webhook` endpoint receives `checkout.session.completed`,
`checkout.session.expired`, `checkout.session.async_payment_succeeded`,
`checkout.session.async_payment_failed` and `invoice.paid`. One-time settlement
and paid subscription cycles are recorded in the company test tables, outside
customer billing and accounting.

Each test checkout attempt saves its Stripe request before making the call. A
retry uses the saved request within Stripe's idempotency window. After that
window, a signed event can still reconcile an uncertain attempt. The portal
waits for Stripe to confirm expiry or failure before offering a replacement.
Company test subscriptions and their cancellations use the UTC renewal month.

The production runtime's standalone `--verify-company-stripe-test-projection`
accepts a private JSON file with `apiKey` and `taxRate`. It reads the configured
rate from Stripe and verifies that the rate is active, inclusive, 25% and in
Test mode with a single read-only API request. A successful checkout and signed
webhook are verified under Platform #7239.

The standalone `--verify-company-stripe-checkout-projection` takes the same file.
It opens test payment pages for private and business customers in Danish and English.
It checks one-time prices and monthly hosting with and without add-ons. For a company
in another EU country it sends the reverse charge invoice footer. The fictional customer
stays in Stripe's sandbox after the check. The email address uses `example.com`.

The check reads each open session back from Stripe. It checks the reference, Test mode,
currency, payment type and amount due. Hosting costs nothing at checkout, so it checks
the monthly prices separately. It closes each page even after a failure or cancellation.
It makes no payment, opens no browser and sends no email.

The restricted test key needs read access to Tax Rates and read and write access to
Checkout Sessions and Customers. A refusal names the step. The check tries the other
orders and reports all failures, including any page it could not close. It has 90 seconds
and prints one receipt line on success.

The standalone `--verify-company-stripe-offer-products-projection` takes `apiKey`,
`taxRate` and a `products` object with the `website`, `app` and `service` keys. Give
each key a different existing Stripe Test mode product ID. `service` is the integration
offer. The check opens one unpaid page per offer using a fictional accepted quote and
the configured tax rate. It reads back the product, DKK price and amount due and closes
each page. These test products are used only by this check.

The standalone `--verify-company-stripe-pace-projection` takes the same file and proves the
portal's Pace changes against Stripe itself. It creates a Stripe test clock with one test customer
and three hosting subscriptions, moves the clock past three renewals, and calls the same code as
the portal to start, repeat, withdraw and end Pace. Every renewal must be charged once, at the
agreed price with 25% VAT included. The check deletes the clock at the end, and Stripe then deletes
the customer and subscriptions. Two test prices stay for the next check. The key also needs write
access to test clocks, customers, prices and subscriptions, and read access to invoices; a missing
permission is named by its step. If everything passes except a start in the month right after the
order, the check fails with exactly that reason.

### One-time offer test products

The sandbox checkout trial uses three fixed products for Website, Web app and
Integration. From `server/`, plan their setup with the approved restricted Test
mode key file. The plan reads all three product IDs and reports which products
can be reused and which need to be created.

```bash
go run ./cmd/stripe-sandbox-offer-catalog --test-key-file /path/to/stripe-test-key
```

In the protected sandbox run, add `--apply` to create the missing products.
The key needs Products read access for the plan and write access for apply.
The command refuses a mismatched product before creating any missing ones.
Run the plan again to read back the setup. All three actions must be `reuse`.
Use each `offer` and `id` pair in the checkout verifier's `products` map.
The accepted test quote supplies each checkout amount, currency and tax.

## Our own applications

A repository says for itself which applications it holds, in `.github/devantler-tech.yaml` on its default
branch. The portal registers each one in the company workspace, so nobody has to click through a request,
an offer and an order:

```yaml
applications:
  - key: khoist-documentation
    title: KHoist documentation
    product: website
    address: https://khoist.devantler.tech/
    pace: pace-slow
```

| Field     | Meaning                                                                    |
|-----------|----------------------------------------------------------------------------|
| `key`     | A name that never changes. A new key registers the application again.      |
| `title`   | The project's name in the portal                                           |
| `product` | The kind of application, from `offerings.json`                             |
| `address` | Where it runs                                                              |
| `pace`    | A Pace add-on such as `pace-slow` for new features. Leave it out for none. |

The policy `portal-application-files` in `devantler-tech/.github` names the repositories that the portal may
read, and only our own belong there. A file with a mistake registers nothing, and neither does a key that two
repositories use. The other repositories go on.

To register a new application:

1. Add its repository to the policy, unless it is already there.
2. Merge the file in that repository.

The portal reads the files in the background when it starts and every ten minutes, and registers what
is new through the same functions as the pages: a project started by the operator, the offer for an
application that already runs, its acceptance, an internal order with 0 DKK to pay, the repository, and
the record that we took the application over.
The order keeps the list prices. It has no Stripe test checkout, no invoice and no charge, and it never
counts as a customer or a sale.

- It needs `PORTAL_PROJECT_CODE_IDENTITY_PROJECTION_FILE`, the identity that the token broker takes.
- It needs `PORTAL_INTERNAL_REGISTRATION_FLAG` besides the settings for internal orders, the approval of
  the company workspace, an operator who has signed in, and a contact on the company workspace for the
  order confirmation. Until then it tries again every ten minutes. The portal serves in the meantime.
- It reads what is there before each step, so it continues after an interruption, and a restart or a
  second server registers nothing twice.
- It leaves what a person decided. It doesn't order an offer that someone changed or withdrew, and it
  doesn't touch a project that was closed or withdrawn.
- After automatic takeover, a title or address change in the same repository updates the request page
  for the company and the operator. The original offer, acceptance and order still show the agreed terms.
  The application keeps its existing Pace.
- The records name the operator whose access it uses. The project and the record of the takeover say that
  the portal did it automatically.

### Verify a new registration

After the next poll, search for the declared title under **Project requests** in the operator portal.
Open the company workspace's request and check that its **Brief** identifies the automatic registration
and shows the declared address. Check the saved **Project repository** and the **Taken over by Devantler Tech**
entry under **Project updates**. From the operator overview, choose **Open company workspace** and open
the same request to check that its order says **0 DKK to pay** and shows the selected Pace if the file names one.

- **Our own applications that can’t be registered** shows read and validation problems, with the repository
  and line when available. Correct the file on the default branch or resolve the reported read problem, then
  check again after the next poll. File errors take precedence over removal notices.
- **Our own applications that no file names any more** links to requests whose entries are missing. Any
  existing order continues. Restore the original entry if the application still runs. If it has been
  retired, confirm the last month of service and use **End monthly services** on the linked request.
- If the request is missing or incomplete and the list has no relevant message, check that the deployed
  release includes registration, the prerequisites above are in place, and the repository is in the policy.
  Both registration notices are absent before the first read or while registration is off. Once enabled,
  check the server log if the request is still missing or incomplete after a poll. If it has an acceptance
  and is still waiting for an order, check the [order confirmation requirements](#emails). Keep the same
  key so the next poll can pick up where it left off.

## Orders: one collection path

Paths below are as the portal serves them at the root of its own host, `portal.devantler.tech`.
When it shares a host with the public site (local runs and most tests), each is under `/portal`.

When ordering starts, the offer shows the accepted payment methods and the service area outside
any collapsed section (Consumer Contracts Act, section 11(4)). After the client accepts the
current proposal, the receipt page shows the payment method or offers a choice when both
methods are available.
Just before the button it repeats the scope, the one-time and monthly prices and their terms,
and the delivery window in the confirmation's own words (section 8(1)). Beside each monthly
amount, each monthly add-on included, it states how long the amount runs and how and when it
ends: billed from the month after the order until the client ends it on the request, stopping
after the billing month in which it is ended (`monthlyAmountTerm`, the same wording table as the
monthly billing notice). The **How ordering works** disclosure beside the agreement explains
the ordering steps, how to correct a mistake, the available languages and where to reopen
the stored agreement (e-commerce act, section 10).
The button reads **Bestil med betalingspligt** / **Order with obligation to pay**, as the
Consumer Contracts Act, section 12, requires of an order button.
Placing the order binds that acceptance to exactly one collection path, so an order never has
both a Numina invoice and a Stripe charge.

- `POST /requests/{id}/orders` takes only the acceptance ID, the chosen `collection`,
  the CSRF token and the language. It uses the same request lock and current client membership
  as acceptance, and only the **current** acceptance with a non-zero price can be ordered.
- One order per request (`portal_orders`, migration v16). A retry with the same acceptance and
  path returns the existing order; a different path or acceptance is a conflict. A later
  iteration is a new request.
- The order copies the accepted one-time and monthly amounts. Monthly billing starts on the 1st
  of the month after the order.
- The paths are **invoice** (bank transfer), the default, and **card** (card or
  MobilePay through Stripe). Each has its own gate, and the client sees the available methods.
  Customers who need EAN delivery contact Devantler Tech before placing an order.

## The invoice path (Numina)

`Foundation.SyncInvoiceBilling` runs every 15 minutes in the server process when a Numina key
is configured. One replica runs each pass (a PostgreSQL advisory lock); the others skip it.
For each invoice-path order it:

1. Records each due **charge** before calling Numina (`portal_order_charges`): the acceptance
   invoice for the one-time amount, then one charge per month from the first billed month to
   the current Copenhagen month. Each charge has a durable identity,
   `portal-<order>-<period>`, and exact net and VAT amounts inside the VAT-inclusive price.
2. Finds or creates the client's **Numina contact** from the portal contact profile (company or
   name, email, attention person, and the customer's billing country, address and CVR number).
   Only a contact whose country is `DK` is invoiced automatically with Danish VAT. A contact
   with the same email is reused only when the customer's sign-in has verified that address, and
   creation carries an `Idempotency-Key`. A contact the portal creates gets a customer number
   for the workspace, so it is found again when Numina's reply was lost. The portal already tries this when
   the order is placed, and each pass tries again. Later passes update
   name, email and a Danish address. They fill in the country and CVR number only where Numina
   has none, so those details and an EAN number set in Numina are kept.
3. Creates the **draft invoice** with the identity as `Idempotency-Key` and in the memo. Before
   creating, it lists the contact's invoices and reuses one whose memo carries the identity, so
   a lost reply never creates a second invoice. Issue date is today, due date 14 days later.
   One line: the accepted scope's first line (plus the month for monthly charges), at the net
   price, with the configured sales account and the VAT code set on the line itself, so the
   account's own default cannot change the total.
4. **Books** the invoice (safe to repeat), then **sends** it by email with its own idempotency
   key. For an agreed EAN e-invoice, the operator uses the existing invoice in Numina and
   checks its delivery status there. A Numina sandbox permits booking and polling, and returns
   `403` for delivery by either channel. [Numina invoice delivery contract](https://developers.numina.app/api/invoices/send-invoice)
5. **Polls** the invoice. The charge is settled only when Numina reports `payment_state`
   `paid`, nothing outstanding, and a `settlement` paid with money: nothing credited,
   written off or closed as a difference, and for a DKK invoice exactly its total. Any other state, including
   `covered_by_unmatched_payments`, waits until the payment is matched in Numina.

A charge is **held** when the portal must not decide it alone: the client has no contact
profile yet, two Numina contacts share the client's email, an existing contact has the client's
unverified email or belongs to another workspace, another Numina contact has the client's CVR number
and no contact is linked yet (a linked contact is invoiced without that number), the client has chosen another country or the Numina contact's country is not
confirmed as Denmark (another country needs reverse charge or another VAT treatment), or a
draft or booked invoice differs from the charge in total or currency. The operator sees
the agreed amount and the different invoice total when Numina is available. The portal
leaves the payment and any refund on that invoice to the operator. A charge is also held when
Numina closed its invoice without that payment: credited, written off, reversed or closed with
a difference. Numina shows such an invoice as paid with nothing outstanding, but it never
funds the order, and the portal never books or sends it again. To resume, book a replacement
invoice with the same reference in the memo: the portal adopts it and follows its payment. After a withdrawal the credit
note is the expected end, so that charge is left as it is. The operator page shows each held
charge's reference. Invoice it by hand in Numina with that reference in the memo: the portal
adopts an invoice (never a credit note) whose memo carries it, a booked one before a draft. A
charge that already has a rejected draft switches to a booked replacement. It follows the invoice's payment and leaves
sending to whoever booked it, and it records that together with the reference, so a failed step
afterwards never sends it again. A draft is booked only for a contact confirmed as Denmark and
only when its total is exactly the charge in DKK. Each pass tries held charges again, so fixing
the contact or the draft resumes them, and no second invoice is created once one carries the
reference. Before booking, the portal checks for withdrawal and records the booking
attempt together. It checks again before sending. If the customer withdraws during
booking, the operator handles the credit note and the portal sends nothing.

The client's receipt shows each invoice as being prepared, invoiced and awaiting payment, or
paid. The operator's request page shows the order, each charge's state, Numina invoice number
and whether it was sent. Reminders (rykker) stay a Numina task.

## The card path (Stripe)

Card payment requires a Numina contact linked to the workspace with its country confirmed as
`DK`. The customer enters country, address and any CVR number once in their contact details, and
the order page links there while card payment needs them. When they place a card order, the portal
creates the Numina contact, or completes the existing one, and links it before the order's
transaction starts. The link stays when the order itself is refused, so the customer can try
again. Nobody has to prepare anything in Numina. Viewing pages never writes to Numina.

An existing contact is taken over only when the customer's sign-in has verified the same email.
Another customer's CVR number, two contacts with the same email, an unverified match, a contact
of another workspace and a country outside Denmark are left to the operator, and checkout does
not offer card payment for them. When the details are complete but
cannot be confirmed, checkout says so and does not ask for them again. Without confirmation, a new
order offers invoice payment when enabled. A customer who chose a country outside Denmark and the EU
cannot order in either way: checkout says that the project needs a separate assessment first, and the
operator sees the country before sharing an offer. The portal records no assessment, so such a project
is agreed outside it. The portal reads the linked contact when showing the
choice, placing a card order and creating each Checkout Session. A missing contact or an unavailable
lookup blocks those actions. The portal hides payable links and the retry action on an
existing order while confirmation is unavailable, and continues processing signed events
for sessions already issued.

For those cases, correct the contact in Numina, including its billing country. In the operator
portal, open the workspace, compare its saved contact email with Numina, and choose
**Link Numina contact** under **Workspace settings**. The portal links one existing match.
It refuses an ambiguous address or a contact linked to another workspace. Linking works
with invoice collection off and changes no provider record. The portal rechecks the
country on the linked contact when the customer checks out.

The client can pay by card or MobilePay. Stripe issues a full VAT invoice for each payment, and
the portal emails it (see [Emails](#emails)). The receipt also links to the invoice of each paid
charge. Stripe's links expire, so the portal asks Stripe for a new one each time.
The Stripe invoice is the sale document. [Bookkeeper](https://github.com/devantler-tech/bookkeeper/issues/25)
owns reconciliation of Stripe sales, fees and payouts in Numina. The portal creates Numina
invoices only for orders on the invoice collection path.

- **Checkout.** Placing a card order creates one Stripe Checkout Session per amount and shows
  each as a **Continue to payment** link on the receipt. The portal's CSP allows form posts only
  to itself, so the order form never redirects to Stripe.
  - The one-time amount uses `mode=payment`, by card or MobilePay.
  - The monthly amount uses `mode=subscription`, card only, with `proration_behavior=none` and
    its billing anchor at 00:00 UTC on the 1st of the first billed month (01:00 or 02:00 in
    Copenhagen). Nothing is charged before the anchor; Stripe then charges on the 1st of each
    month, and renews on the anchor's UTC day. If that month has already begun, the anchor is
    the next 1st. The order and its confirmation retain the earliest agreed
    month. After settlement, the receipt identifies the first month actually
    charged and the invoice email names the period it covers.
  - The two are separate sessions because Stripe refuses one-time prices in a subscription
    without proration. Payment methods come from the Stripe Dashboard: no session sets
    `payment_method_types`, and Stripe offers MobilePay only for one-off payments.
  - Amounts are VAT-inclusive DKK, and every line carries the configured tax rate: a manual,
    inclusive 25% Danish VAT rate (`PORTAL_STRIPE_TAX_RATE`). Stripe Tax is not used. Before
    its first Checkout, the server reads that rate from Stripe and refuses to create any session
    until it is active, inclusive and exactly 25%. An exclusive rate would add VAT on top of the
    agreed price, and another percentage would put the wrong VAT on the invoice.
  - **A full VAT invoice for every payment.** Checkout requires the billing address and offers a
    business its legal name and VAT number (`tax_id_collection`). The one-time session sets
    `invoice_creation[enabled]`, so Stripe issues a paid invoice that shows line amounts without
    VAT (`amount_tax_display=exclude_tax`), the VAT rate and the VAT amount. A subscription
    already gets an invoice for every charge. That invoice is the full invoice a business
    customer needs under the VAT order, section 58(1); a card receipt alone is not. Stripe charges
    0.4% of the amount, at most USD 2, for each one-time invoice; subscription invoices are part
    of Stripe Billing's fee.
- **Sessions are kept.** Every session is stored with its order, purpose and attempt
  (`portal_card_checkouts`), and moves between `open`, `processing`, `paid` and `closed`. Only
  Stripe closes a session: when it reports the session expired or its asynchronous payment
  failed, the receipt offers **Start card payment**, which creates a new attempt with `Idempotency-Key`
  `portal-<order>-<purpose>-checkout-<n>` plus a fresh random suffix for each try. Stripe caches a
  failed reply, even a `500`, under its key, so a fixed key could never recover. A session whose
  reply was lost was never shown to anyone and only expires, and one session is stored per attempt. An open, processing or paid session is never
  replaced, not even past its expiry time, because Stripe never expires a completed session and
  its completion may still be on its way. A closed session stays closed when an unpaid completion
  arrives after its failure, and a replaced one still resolves to its own order.
- **A page the order never got is prepared later.** The order is saved before Stripe is asked. If the
  portal stops or Stripe fails in between, the card worker prepares the missing page from two minutes
  until a day after the order. It never replaces a page that has expired: the customer does that.
- **Funding comes only from signed webhooks.** `POST /stripe/webhook` sits outside
  sessions and CSRF, reads at most 256 KiB, verifies `Stripe-Signature` (HMAC-SHA256, five
  minutes' tolerance) and applies each event exactly once (`portal_stripe_events`). A failed
  step answers `500`, so Stripe retries. Events are resolved only through the portal's own
  stored sessions and subscriptions; any other session is ignored.
  - `checkout.session.completed` with `payment_status` `paid`, or
    `checkout.session.async_payment_succeeded`, funds the one-time amount. An unpaid
    completion marks the session as processing.
  - A subscription's completion records its subscription ID. Each `invoice.paid` with
    `billing_reason` `subscription_cycle` funds its month. An invoice that arrives before the
    completion event is deferred with `500` when it carries the portal's order marker, and
    ignored when it does not (another integration on the same account).
  - `checkout.session.expired` and `checkout.session.async_payment_failed` never fund; they
    close the session.
  - The paid amount and currency must equal the order's amount for that period exactly.
    A browser return to the receipt is never proof of payment. The success address only makes the
    page say that a payment just made is waiting for confirmation; the link stays until Stripe's event
    arrives.

## Agreed discount

An offer may be priced below the catalogue price it started from (`catalogue_one_time_minor`
and `catalogue_monthly_minor`). `discount.go` derives the discount from those stored values and
never changes an amount: the order still stores the offer's own prices.

- The order form, receipt and order confirmation name the normal price and the discount.
- The invoice and Stripe lines do too, for each period they bill.
- An offer with a one-time price of 0 DKK creates no one-time charge for the offer itself and
  takes no launch place. Without paid one-time add-ons, no one-time Checkout opens and the
  customer pays only the monthly subscription. Paid one-time add-ons still have their own
  one-time Checkout.
- The launch discount comes off the offer's own one-time price, after an agreed discount. Each
  is named once.

## Launch discount

The `launchDiscount` in `internal/identity/offerings.json` mirrors the published offer.
It applies only to the one-time price on orders with hosting.
The portal refuses to start with any other `appliesTo` or `requiresHosting`.

- An order qualifies when it has both a one-time and a monthly (hosting) price. The discount is
  `percent` of the one-time price, rounded to whole kroner. Hosting always keeps its full price.
- Places count customers, not orders. A client takes at most one place, with their first
  qualifying order, and only that order is discounted. A place is never reused: a withdrawn or
  ended order keeps it, and the retention purge removes only who held it.
- The order takes its place in the same transaction that inserts it, under a transaction-scoped
  advisory lock, so two orders never take the same place and the 51st order finds none
  (`portal_launch_places`, migration v24, with a unique place number as a second guard).
- The offer ends at `until`, even when places are left. The database's clock decides, read after
  the order has the lock, so the time of the order counts and not the time of the offer.
- The order stores the discounted one-time price, so invoices, card payments, work funding,
  withdrawals and settlements use it unchanged.
- The shared proposal, the order summary before the button and the order receipt show the
  discount as its own line, with the offer's sentence. The order form carries whether it
  showed the discount. If the last place went or the offer ended in between, the order is refused and the receipt
  shows the full price with the reason, so nobody is charged a price they did not see.
- The Numina invoice line and the Stripe Checkout line carry the discounted unit price, and
  their description names the full price and the discount, for example
  `… — normalpris 6000 DKK, introduktionsrabat 25 % −1500 DKK`. A unit price that already includes
  the discount is valid on a Danish invoice. No Stripe coupon or negative Numina line is needed.
- The order confirmation email names the discount, and the operator's page shows the place.

## Add-ons

The standard add-ons (`addons` in `internal/identity/offerings.json`, which mirrors the public
site) are the only extras with fixed prices. Each has an id, a
kind (`one-time` or `monthly`), a VAT-inclusive price in whole kroner, the offerings it fits,
an optional unit limit (`max`, for example per extra language) and EN/DA text. The portal
refuses to start with an add-on it cannot sell.

- The receipt lists the add-ons that fit the request's offering, monthly ones only when the
  proposal includes hosting. The client ticks them and shows the price again: the summary
  before the order button then lists each add-on and the total. The order form carries the
  choice, and a retry with another choice is a conflict.
- At most one pace (`tier`: slow, medium or fast) per order. A customer's pace is stored apart
  from the order's add-ons and price (`portal_order_pace_choices`), because it waits for the
  completed project; see *Pace and fair use*. Internal orders and orders placed before that rule
  include it in the monthly price.
- The order stores each add-on with its unit price at the time (`portal_order_addons`,
  migration v25), and its one-time and monthly prices include them. Invoices, card payments,
  funding and withdrawals therefore use the totals unchanged.
- The launch discount takes off the proposal's own one-time price only, never an add-on.
- The Numina invoice has the order's own line, then one line per add-on the period charges:
  one-time add-ons on the first invoice, monthly ones on every monthly invoice. Stripe Checkout
  has the same lines, one-time ones on the payment and monthly ones on the subscription.
- The confirmation email, the receipt and the operator's page list the add-ons.
- **Ending one add-on** (Consumer Contracts Act, section 28 a): the receipt lets the client review
  the last billed month, the charge that stops and the remaining monthly amount before confirming
  (`POST /requests/{id}/addon-end`, `portal_addon_ends`). Later monthly charges, invoices and card
  renewals leave that add-on out. A card order's subscription then loses the add-on's item (its product carries
  `portal_addon` metadata), without proration. The end is recorded first, and Stripe's confirmation
  on its own (`portal_addon_removals`): if Stripe fails or its answer is lost, the card worker asks
  again every minute, and the operator's page offers to ask at once. An add-on ended while the monthly Checkout is still
  open is removed when its subscription completes, before that event counts as processed. Ending a pace drops the client's pace after that month.

## Pace and fair use

For Pace, no delivery
time is promised. See [Hosting, Pace and ending them](https://devantler.tech/terms/).

- **Pace.** A client's pace is the first served among the monthly add-ons of their orders
  that still bill. The operator's request page shows the current tier and confirmed funding.
  Settlement at an earlier tier cannot authorize work under a newly purchased tier.
- **Rollout of paid Pace changes.** Leave `PORTAL_PACE_PURCHASES_FLAG` unset or false through
  the release. In a separate reviewed activation, set it to true once every portal replica
  serving customer requests can read v106 agreements and handle their withdrawals, and
  connections to older replicas have drained. A pause of new purchases leaves receipt
  acknowledgments, withdrawals and ordinary Pace endings available. After activation,
  any rollback must use a version that can still serve those agreements and their withdrawals.
- **Pace ordered at checkout.** It costs nothing and starts nothing until the operator marks the
  project complete. That creates its agreement at the price shown at checkout, starting at the next
  renewal, and emails the customer the month. The billing workers retry a start that failed. A card
  subscription can take Pace only after its first renewal, so a card project completed in the
  month it was ordered starts Pace a month later. On a card, completion counts in
  the Danish month although cards renew at midnight UTC. The customer sees the choice and can end it
  at any time before it starts, also before the first card renewal. Ending or withdrawing from the
  order drops it.
- **Pace ordered later.** The customer can order Pace in the portal once the operator has marked the project
  complete (`portal_order_completions`). It starts at the next renewal, the 1st of the following
  month. A card order inside the worker's lead time before a renewal starts a month later. The order
  requires a separate, unticked request to start within the withdrawal period (`early_start`),
  stored as `early_start_at` (migration v109). Ending Pace needs neither.
- **Withdrawing from started Pace.** The customer can withdraw until the withdrawal period ends,
  counted from the confirmed receipt of the confirmation email. The customer pays for the work done
  until then. The operator's page asks for the refund of the rest within 14 days; the operator
  decides the amount and makes the refund by hand. On a card order, `portal_card_pace_reversions`
  records the renewal where Stripe must stop charging it, and the card worker restores the earlier
  plan there. It does so also when Stripe's reply to the change was lost, and until the last month of
  an order that ends later. A renewal already invoiced with the withdrawn Pace is still recorded as
  paid. A removal that misses its renewal, for example while Stripe is unavailable, stays due until
  Stripe has the earlier bill; the customer cannot order Pace again before that. Refunding at most
  the withdrawn Pace of a card month leaves the rest of that month funded; a larger refund reverses
  the month. Such a partial refund is counted if the customer later withdraws from the whole order;
  subtract one made before v111 by hand. The amount owed after a withdrawal is capped at the charges
  that were not reversed, or the price of the order if that is higher. On an invoice order, a month
  already recorded with the withdrawn Pace but not yet invoiced is held for the operator to invoice.
- **Withdrawing from Pace.** The project page has a separate withdrawal function for each Pace
  agreement: the customer confirms their name, and the emailed receipt states the agreement, the
  name and the time (section 20 a). The box for the start also asks the customer to acknowledge
  when the right ends (section 13(3)). Checkout shows the monthly total with Pace before ordering.
- **Pace agreed before v109.** Its start still waits for the buyer's receipt and the end of the
  withdrawal period, and the order shows the resulting date.
- **Changing Pace on an invoice.** On an eligible hosting project, the customer reviews the full
  monthly price and first month. The review and original written confirmation explain how
  the plan continues until the customer ends or changes it and where to review an end. The
  review fingerprint covers that wording. The current price continues until the change starts.
  Withdrawing brings the earlier plan back.
  Ending Pace takes effect at the
  next renewal that has yet to be billed, cancels any future Pace change, and keeps hosting and
  other add-ons running. Confirmations and withdrawal receipts go through the portal's mail sender.
- **Changing Pace on a card subscription.** Eligible card orders show the same price and terms
  review. The portal records the exact recurring Stripe price and existing subscription when the
  customer agrees. The card worker changes only the
  Pace item before the first agreed renewal, without changing the amount of an existing invoice.
  After a lost Stripe reply, the portal checks that the new renewal follows the previous invoice
  before it records the change. The signed renewal event only funds the changed plan after that
  confirmation. This path requires `PORTAL_CARD_PACE_FLAG`, which is off by default. Each agreed
  price is a monthly Stripe price under `devantler-portal-<add-on>-dkk-<minor-units>`. The portal
  creates it the first time a customer agrees to it, uses it again after that, and checks it against
  the agreed tier and amount every time.
- **Ending Pace by card.** The current billing month is the last one with Pace. Starts and
  level changes need seven minutes before renewal. An end can still reach Stripe while more
  than five minutes remain. After that, the worker waits for the next billing cycle and removes
  Pace from future renewals. If the paid invoice matches the exact previous bill, hosting stays
  paid. The operator returns the extra amount for Pace immediately in the Stripe Dashboard.
- **Fair use.** A client with hosting has one request in progress at a time. A new request is
  refused (409, with the reason) while another of theirs is still in progress. The check
  runs in the request's own transaction under a per-client advisory lock, so two at once
  cannot both pass. A retry of the same submission is not a second request.
- **Finished.** An operator-verified handoff or closeout lets the client send the next request.
  The operator can also choose **End or cancel** and confirm **Close request**
  (`POST /operator/requests/{id}/finished`, `portal_request_closures`, migration v26).
  Without hosting there is no limit on requests for quotes.
- Both need the order gates. With them off there are no orders and no limit.

## Ending and reversing orders

- **Ending monthly billing.** Under **End or cancel**, an operator chooses an order's last billed
  month, from the current month on, and confirms the date once (`portal_order_ends`). The same month
  again is a retry. The operator cannot replace that month. If the customer has since
  shortened the notice, a retry asks Stripe for the earlier end.
  - On the invoice path, the Numina sync creates no monthly charge after that month.
  - On the card path, the portal asks Stripe to end the subscription at 00:00 UTC on the 1st
    after that month, exactly when it would renew, without proration. Stripe's confirmed date
    is recorded (`portal_card_cancellations`) and shown. Until Stripe confirms, the card worker
    asks again every minute, and the page offers to ask at once, even after that month. Once the renewal has passed unconfirmed, the
    portal ends the subscription at once; a month it charged never funds the order and is
    refunded by hand. A subscription that completes after the order ended is asked to end as
    soon as it is recorded.
  - A renewal paid after the last billed month never funds a month, and an ended order offers
    no new subscription Checkout.
- **The client ends monthly billing.** A consumer must be able to end a subscription where
  they agreed to it, here the portal (Consumer Contracts Act, section 28 a). On the receipt,
  **Gennemgå opsigelse af hosting** / **Review ending hosting** leads to a dated confirmation
  (`POST /requests/{id}/order-end`) that makes the current month the last billed one. The review shows the charge that stops and when
  hosting and add-ons end. Existing invoices and payments still apply. The customer uses an
  unchecked acknowledgment and a separate confirmation button for either billing end. The
  request lock binds the confirmation to current membership and the exact reviewed details.
  If the month or amounts change, the receipt asks the customer to review again. The end
  records the client's identity and agreed text (`client_confirmation`, migration v83).
  Until the operator's last month, the client can still end the whole order, a monthly
  add-on or Pace earlier. The order's own path must be on. A shorter whole-order notice
  and Stripe's confirmation are appended separately (`portal_earlier_order_ends` and
  `portal_earlier_card_cancellations`, v138). Neither replaces the original record.
  An equal or later month cannot extend the order. If Stripe does not confirm the card
  subscription's end, the client's end still stands, and the card worker and the operator's
  page ask again as above.
- **The client withdraws.** The ordinary 14-day period starts when the customer receives the
  required withdrawal information on a durable medium if that is later than ordering
  (Consumer Contracts Act, sections 18, 19 and 20 a). While receipt is unproven, the portal
  keeps the withdrawal action available through the statutory outer limit of 12 months after
  the initial 14-day period. The portal offers the same action to all customer workspaces.
  Internal test orders use the simulated 14-day window.
  - The receipt shows **Fortryd aftale** / **Withdraw from contract**. Only internal test
    orders show a last day. The outer limit is not the customer's deadline. The button
    opens a separate **Bekræft fortrydelse** / **Confirm withdrawal**
    (`POST /requests/{id}/withdrawal`), under the same request lock and client membership as
    the order. The period ends at midnight in Copenhagen after the 14th day. A last day that
    is a weekend, a public holiday, Constitution Day, 24 or 31 December moves to the next
    working day (section 19(6)).
  - The withdrawal is recorded once (`portal_order_withdrawals`, migration v21) and stops all
    further billing. The invoice path creates, books and sends nothing more, not even the
    first invoice or one held before the withdrawal; a booked invoice is only followed to its
    payment. The card path offers no Checkout, and the card subscription ends when it would
    first charge, or at once if a month was already charged. That end takes precedence over
    one scheduled earlier, unless the earlier one comes first, and Stripe's confirmation is
    recorded on its own (`portal_withdrawal_cancellations`); the earlier record stays as it
    was. No end of monthly billing is admitted after a withdrawal, so nothing can push that
    end back. If Stripe does not confirm, the card worker asks again every minute. Until then the
    operator's page says so, to finish in the Stripe Dashboard. A renewal after it never funds a month, and a withdrawn order funds no work
    approval.
  - The portal asks Stripe to close the order's open payment pages, again every minute until
    Stripe reports them closed. A page that was just paid cannot be closed; that payment then has
    to go back.
  - Refunds stay with the operator, whose page shows the withdrawal. They refund what was paid
    without undue delay and within 14 days by the same payment method: a Stripe refund, or a
    Numina credit note. They also confirm the withdrawal to the client by email. The client's
    receipt shows the time and asks them to keep it.
- **Project start and withdrawal.** New project delivery windows run from the order date.
  The paid project checkout requires the client's express request to start within the
  withdrawal period and acknowledgement that withdrawal ends at full performance. A separate
  control requires acceptance of the agreement terms (`terms_accepted`); a new Pace order
  requires that one too. No new project, appointment or Pace order waits for the withdrawal
  period to end. The controls start unchecked. `portal.js` keeps
  the order button disabled until every required control is checked, and the server refuses an
  order without them. Checkout explains proportional payment on withdrawal after work begins
  (Consumer Contracts Act, sections 13(3), 18(2)(2), 21 and 25).
  - The request is dated with the order (`early_start_at`, migration v22) and retained with
    the agreement. Internal projects record the same start timing through the internal order
    action. Work still requires the applicable approval and funding evidence.
  - Existing orders retain their recorded timing on retry. Where there was no request to
    start early, work approval waits for the withdrawal period to end (`WORK-APPROVALS.md`).
    Customer receipts explain that rule without inferring the date from the order timestamp.
  - With it, the operator uses **Mark as delivered** once the work is finished
    (`portal_order_completions`). That ends the right of withdrawal for an order without
    monthly services: the receipt says so, and a withdrawal is refused. Hosting and Pace are
    not finished with the project (section 18(2)(2)), so an order with them keeps the right. An order without it can be marked finished once its withdrawal
    period has ended.
  - The operator's page shows whether the customer answered that the delivery works. That answer
    collects feedback on the agreed scope and never blocks completion: without it, the operator
    ticks a separate final decision (`final_decision`) that the agreed scope is delivered. The
    terms make that decision final for a business only: a term that lets the trader alone decide
    whether a service conforms is on the EU list of terms that may be unfair to consumers
    (Directive 93/13/EEC, annex 1(m)).
  - A client who withdraws after an early start pays for the work done until then, in
    proportion to the whole agreement. The operator records that amount once, in whole DKK
    and at most the order's one-time and monthly amounts, or what the client has paid if that
    is more (`portal_withdrawal_settlements`).
    The receipt then shows it, and says that the rest is refunded only when the client paid
    more. Without an early start the client owes nothing, so no amount can be recorded.
- **Stripe ending a subscription on its own.** `customer.subscription.deleted`, for example
  after failed renewals, records the order's end, unless the operator or the client already
  ended it. The last billed month is the one the subscription had paid in advance when it
  ended. An end that arrives before the subscription's Checkout completion answers `500` when
  it carries the portal's order marker, so Stripe retries it.
- **Keeping hosting without the card.** A customer who withdraws the permission for card
  payments, or wants another card, can keep the hosting. The portal cannot change how an
  order is paid, so a new order takes over. See `keep_hosting_test.go`.
  Don't end the monthly billing in the portal here: that email says
  that hosting ends.
  The portal accepts a new **Other requests** entry once the project is handed over or its
  request is closed.
  The customer accepts and orders by invoice or with another card, under the same rules as
  any order. It is billed from the month after it is placed.
  Keep the site running. Before the old hosting ends, record the same repository on both
  requests in the same workspace. This keeps the project's news and open feature requests
  through the change. A different project in that workspace has its own end date. If the
  website is checked, save its public address on the new request too (`REQUESTS.md`, *Check a
  hosted website*): the check on the old request stops when its order ends.
  The customer gets a new order confirmation and a new right of withdrawal with it.
- **Refunds and disputes.** `charge.refunded` (any refunded amount) and
  `charge.dispute.created` record a reversal against the funded charge
  (`portal_charge_reversals`). The charge keeps its settlement, but no longer funds the order,
  and the client and the operator see it as refunded or disputed.
  - A charge names only its PaymentIntent, so the portal asks Stripe which Checkout Session or
    invoice that PaymentIntent paid, and only references the portal stored count. Anything
    else belongs to another integration and is ignored.
  - A refund or dispute of one of the portal's own payments that is not funded yet answers
    `500`, so Stripe retries it after the payment event: a one-time Checkout Session the portal
    stored, or an invoice of one of its subscriptions, known or carrying its order marker.
  - A lost dispute counts its amount as returned. `charge.dispute.closed` reports the loss,
    unless the dispute was lost as it opened.
  - A won dispute is not restored automatically; the operator decides.
  - `refund.failed` matches the same payment and reads the charge's refund list in Stripe.
    The portal counts each succeeded or still-in-flight refund once and excludes failed
    or canceled attempts. The amount still owed returns to the operator's list with the
    Stripe failure reason. Later `charge.refunded` deliveries for that payment read the
    same list so a delayed event can't hide a failed refund or double-count a replacement.
    The customer and the operator see the same total. The customer sees when a refund failed.
    Only the operator sees the reason.
- **Payments that need the operator.** The operator's request list and the request itself say
  what to do (`payment_attention.go`). The lines are read from the records, so they end when
  the records are in order. Nothing is refunded automatically:
  - A withdrawn order holds more than is owed for the work done, also when the customer paid
    after withdrawing. The line names the last day for the refund, 14 days after the
    withdrawal, and counts what Stripe has already refunded. The portal cannot see a bank
    transfer back, so an invoice's line ends after 60 days.
  - A card payment pays for nothing: a wrong amount or currency, or a renewal after the order's
    end or withdrawal. It is kept in `portal_card_money` until all of it is refunded or lost in
    a dispute. A renewal that already funds its month stays settled when Stripe reports it again.
    A full refund of a one-time payment closes its session, so the customer can pay again.
    A month paid with a wrong amount is still unpaid after its refund, but is not listed.
  - A dispute does not end either line, because an inquiry moves no money and a won dispute
    gives it back. The line then asks the operator to check the case in Stripe first.
  - Monthly billing has ended here, but Stripe has not confirmed that its subscription has.
    Ending it in the Stripe Dashboard clears the line.
- **Numina credit notes stay manual.** The operator issues a credit note in Numina by hand.

## Emails

The portal sends these emails about an order itself, in the language the client used:

- an **order confirmation** when an order is placed (Consumer Contracts Act, section 13). It
  starts with the order number, payment instructions and a link to the portal, then lists prices,
  scope and deliverables. It records the early-start request or the rule for when work may
  begin, explains how the withdrawal period is calculated and how to withdraw, and links to the terms
  with the model withdrawal form. The complete terms and form, including the
  existing privately projected trader address, are copied into the email from
  the runtime's immutable public serving snapshot. Each monthly amount states the same start and
  end rule as the checkout, naming the request under "Your project requests" as the place to end
  it, and the sign-off names the published company phone
  number that the copied terms already state (`LinkOrderTerms` refuses a phone they do not). The original acceptance ID,
  proposal version/content reference and terms reference are retained with it;
- a **withdrawal receipt** when the client withdraws (section 20 a), with what happens to
  what they paid;
- a **note that a monthly service ends** (`ending_mail.go`, migration v114): one when all monthly
  billing ends, a separate confirmation if the customer shortens the notice, and one for each
  add-on that ends on its own. It names the last month the client
  pays for, unless a card payment for it is missing, and what continues. It is sent whether the client
  or the operator ends it. When Stripe ends a subscription by itself, for example after failed
  payments, or before the agreed last month, a separate note only says that no more is charged and asks
  the client to write if they want to continue. Ending Pace through its own form keeps its own
  confirmation. A late note does not count as a fault on the status page.

The law does not require the last note: it asks that an agreement can be ended where it was made
(section 28 a). It is service and proof. A problem report gets no email, because the page shows
that it was received.

A **failed monthly card payment** is Stripe's email, not the portal's: the portal neither receives
that event nor holds the card. The email links to Stripe's page for a new card. It is switched on for the
whole account with *Send emails when card payments fail* under
[revenue recovery](https://docs.stripe.com/billing/revenue-recovery/customer-emails#failed-payment-notifications).
Stripe's documentation does not say in which language it is sent, so try it in a sandbox with a Danish customer first.

The time of an order or withdrawal is Danish time with the UTC offset, because the receipt proves the day.
Each price in the confirmation says that it includes VAT; a reverse charge order explains its prices in one
note instead, and an internal order has none. Order, invoice, invitation and Pace emails say where to write.

Each is queued in the same transaction as the order or withdrawal that causes it
(`portal_mail_outbox`, migration v23), once per order and kind, to the client's contact address.
New orders require a configured sender, complete terms and a contact address;
otherwise the order and its side effects roll back. Until a customer has saved a name, email and country
(Denmark and EU countries are saved only with an address), the order page names what is missing and links to the contact details in place of the
order button; saving them returns to the same order and add-ons. A workspace already linked to a Numina contact needs them too.
The server refuses an order without these details. The client can read the full
terms before ordering, and a changed terms reference requires a fresh review. For a new customer order with hosting, checkout requires both the approved standard processing agreement and the project schedule from the accepted offer. The confirmation freezes both in the language used at checkout.
An existing order's retry acknowledges the original order without replacing its
frozen confirmation, even after the terms or contact change. Withdrawal itself
does not depend on those new-order prerequisites. Its receipt uses the current
contact address, or the original order-confirmation recipient if that contact
has been removed. One replica at a time (an
advisory lock) sends the queue every minute and records each delivery
(`portal_mail_deliveries`). Failed submissions receive their own retry time while the
worker continues with other mail. The delays increase from one minute to at most
one hour and survive a restart. A retry preserves the original message ID. When the
portal stops, for example for a new release, it first finishes the email it is sending
and saves the outcome, so the next start does not send that email again. A message can
still arrive twice when the program is killed in that moment or the mail server's answer
is lost. The operator sees whether an email
is queued, scheduled for retry, or accepted by the relay.

After each paid card charge the portal also emails **Stripe's invoice as a PDF**, in the language of
the order confirmation. In the contact details, the customer switches these emails off or enters
another address, such as the inbox of their accounting software. The choice applies when the email
is sent.

- The email is queued in the payment's own transaction (`portal_invoice_mails`, migration v108),
  once per charge. The PDF is downloaded without the API key, only from Stripe's own hosts.
  The egress rule admits those Stripe lists for invoices and files.
- The attempt is saved as unconfirmed before it is made. A PDF that is not available and a definite
  refusal are tried again after one minute, later up to one hour. An unconfirmed attempt is never
  repeated, so accounting software does not get the same invoice twice. The operator's page shows it.
- After three failed downloads of a PDF that Stripe links to, the next attempt can send the email without it
  if the download still fails. The email says where to open the invoice in the portal. A successful download
  resets the PDF failure count. The operator's page shows the missing attachment for a week.

### Emails that come back

A mail server can accept an email and send it back later. The portal does not hear about that; the returned email
reaches our own mailbox. The operator records it on the customer's workspace page: the kind of email and the day
(`portal_returned_emails`, migration v122). Until it is settled, that page and the request list show it.
It goes away when the customer corrects the address, or when the operator chooses *Handled*. The audit page says who
recorded and handled it. An invoice has its own address when the customer entered one, so only that address settles it.
Customers never see it. An email that nobody can match to a customer stays in the mailbox.

### What a project waits for

A status tells the customer what to do (`portal_project_progress_notes`, migration v127):

- *Waiting for your input* needs a message about what is missing.
- *Ready for review* needs an https link to what is ready, and can have a message.
- *Work in progress* has neither.

The customer reads both on the project's page. The operator can correct them. That keeps the status and its time, and
sends no new email. Earlier versions stay in the database.

The customer answers there (`portal_project_progress_answers`, migration v131): a text when the project waits for their
input, and *It looks right* or *Please change something* when it is ready for review. A change needs a text.

- A status takes one answer. It changes no status, price or agreement, and both sides can read it afterwards.
- An answer belongs to the text the customer saw. If the operator corrected it meanwhile, the answer is refused, and
  the customer gets their words back and is asked to read the new text first. So is an answer to a project that moved
  on, was delivered or was closed.
- The operator cannot correct a text that has been answered. To ask again, they choose another status first.

### Emails about a project

The customer gets a short email when the operator says that the project waits for their input or is ready for their
review, and when it is delivered in full or in part. It links to the request and holds nothing from the project. It
uses the language and the address of the [offer email](PROPOSALS.md#email-when-an-offer-is-shared), and is tried
again in the same way.

- The email is queued in the transaction that changes the project (`portal_progress_mails`, migration v124), once per
  change. The change never waits for the email. A portal without a mail sender queues nothing.
- An email that no longer helps is not sent: the status moved on, the customer has answered it, the order was withdrawn,
  the request or workspace was closed, nobody has access, or three days have passed.
- Completing a project with Pace ordered at checkout gives its own email about when Pace starts.
  A delivery email that hasn't gone out by then is dropped. A customer answer is optional
  (see [Project start and withdrawal](#ending-and-reversing-orders)).
- The operator's page says how the email went, and the request list names one that keeps failing.

### Emails to the operator

With `PORTAL_OPERATOR_MAIL` set and `PORTAL_AGENT_ACTIVITY_FLAG` enabled, the maintainer gets one
bilingual email at 08:00 Copenhagen time for changes queued before then. Later changes wait for the next
morning. A quiet day gives no summary. It counts each project with agent work once. Customer and maintainer
events never count as agent work. The separate categories cover requests, offers, reports of problems,
reminders, closed sign-ins due for deletion and websites back online. On activation the worker picks up
routine agent activity since the previous morning at 08:00 and preserves queued retries. Open Overview
for project names. An unanswered decision without a receipt stays due regardless of age.
A later note on the same stop cannot cause another alert.

Only a website outage or a decision that still needs an answer gets an alert. These decisions are a stopped
agent asking for permission, a customer requesting help or asking about a delivery, and a report of
illegal content awaiting a decision. Two failed delivery checks, a blocked question or a fourth question
also need a decision. A question waiting for the customer only sends the existing customer notice and reminder.
Reports keep their hourly grouping. The mail worker rechecks pending
decisions and the current outage before sending. The daily receipt and its events are reserved together
before sending. Only definite failures retry. The mail contains no customer text, agent notes or website address.
Customer emails, including confirmations, legal notices and receipts, keep their existing timing and content.

With the activity setting off and `PORTAL_OPERATOR_MAIL` set, the existing schedule applies.
The operator gets a short Danish email for each new request, accepted or
declined offer, order and withdrawal. It says what happened and links to the request. It holds nothing
from the customer, not even a name. New reports of problems and of illegal content are announced the same
way. Without the setting nothing is recorded or sent.

- The mail worker finds the events itself (`portal_operator_mails`, migration v115). What the customer does
  never waits for the email and cannot fail because of it.
- One event gives one email. A definite failure is tried again after one minute, later up to one hour. An
  uncertain attempt is never repeated.
- Events older than seven days are not announced, so turning the emails on does not send the portal's history.
  The request list stays the complete overview.
- Reports that arrive close together share one email per kind (migration v116). The next email about that kind
  comes an hour after the last one at the earliest, with everything reported since.
- Customers who open a workspace themselves share one email as well (migration v121): it says how many they are and
  how many requests they sent before their first order. The next one comes an hour later at the earliest.
- A customer who answers that a delivery has a problem, or that they have a question, gives one email (migration
  v125). An answer that it works gives none. The request list marks the request and can show only these, until the
  operator chooses *Mark the answer as dealt with* on the request (`portal_feedback_follow_ups`).
- A customer who ends hosting, an add-on or Pace, withdraws from a Pace agreement or cancels a request gives one email
  (migration v129). It names what ended and, once monthly payments have begun, the month it stops after. What the
  operator or Stripe ended gives none, and the customer is asked nothing extra.
- A sale that goes quiet gives one email (`operator_waiting_mail.go`, migration v130): when a shared offer has had no
  answer for seven days, and when a request has waited two working days for its offer. Saturdays and Sundays don't
  count. Each version of an offer or a request gives one. What has waited for more than two weeks gives none, and
  neither does our own workspace. The customer gets no reminder, because one can need their permission first.
- An answer to a project that waits for the customer gives one email (migration v131).
- An agreed delivery date gives one email when it is three days away and one when it has passed
  (`project_delivery_date.go`, migration v142), as long as the project isn't delivered. A date that passed before these
  emails existed gives the second one, and our own workspace gives none. They need project updates to be on, and have
  no setting of their own.
- A closed sign-in whose last day has come gives one email (`operator_sign_in_mail.go`, migration v132), with a link
  to **Customers**. The mail worker looks once an hour, and those found together share one. Somebody who comes back and
  leaves again gives a new one. While automatic expiry is on, a sign-in with an accepted warning
  only needs attention if it remains after the scheduled deletion date. The two customer emails
  use the verified sign-in address independently of operator mail and billing contacts
  ([customer sign-in expiry](CUSTOMER-IDENTITY.md#automatic-expiry-of-former-customers-sign-ins)).
  The nightly retention job deletes the operator email record with the portal's history of that person.

New complete confirmations retain format-1 producer metadata in the immutable
outbox (migration v30), bound to the exact order, acceptance and proposal. The
terms and complete body have separate SHA256 references. The shared
`readOriginalConfirmation` lookup runs inside a caller's already authorized,
request-locked transaction and returns only missing, prepared or sender-accepted
evidence with its opaque outbox reference, digests and timestamps. It returns no
recipient or email body and grants no authorization or service execution power.
Legacy or unknown formats remain unproven even with a sender receipt; storage
failure returns a sanitized error rather than usable or missing evidence.

Every email has two versions of the same message: the stored plain text, and an HTML version in
the Devantler Tech design (`internal/mail/html.go`). The HTML is made from the stored text when
the email is sent, so the outbox, its digests and its retries hold only the text, and mail that
was queued earlier gets the design too. Text from customers is escaped, the logo travels inside
the email, and nothing is loaded from the internet.

Numina sends its own emails for the invoice path. It attaches the PDF to every
[invoice, credit note and offer it sends](https://developers.numina.app/api/invoices/send-invoice)
and to every [reminder](https://developers.numina.app/api/invoices/send-invoice-reminder). Its API
has no setting for the invoice design or the email text: both belong to Numina's own app.

The portal sends email through its send-only SES sender. The [deployment settings](../deploy/README.md#portal-email-inputs)
select the SES API using workload identity or SMTP submission with STARTTLS. Both transports
use a fixed From address, which defaults to `no-reply@devantler.tech`. A reply goes to
`ned@devantler.tech`, the address the emails name in their text. The outbox
retries definite failures and requires reconciliation when acceptance is uncertain.
While SES is in its sandbox, it delivers only to verified addresses.

The runtime obtains confirmation terms only from its already-admitted serving
artifact after the company disclosure projection, never by fetching the website.
Missing or ambiguous documents keep new ordering closed while sign-in can remain
available. The outbox retains the complete original text under the existing portal
retention policy. The [commerce acceptance check](COMMERCE-ACCEPTANCE.md) requires actual
receipt by the customer after the sender accepts a message.

## Gate and configuration

Every step requires the existing identity, request, triage, proposal, sharing and acceptance
gates plus the false-default `portal-invoice-billing` OpenFeature flag. Its explicit
production setting is `PORTAL_INVOICE_BILLING_FLAG`, using the maintained-provider
JSON documented in [README.md](README.md#explicit-production-identity-profile).
Missing, wrong-type or
error evaluations deny. Turning the flag off stops order placement, hides the order and stops
the sync between calls.

The sync starts only when the portal's own dependencies are configured and
`PORTAL_NUMINA_TOKEN_FILE` names an absolute path to the projected API key. It uses the same
non-root, root/current-user-owned projection reader as the other portal secrets. In production
these settings come from the portal settings projection (`--portal-settings-projection`), like
the sign-in settings; the key itself is a separate projected file such as
`/run/webapp-inputs/numina-api-key`. The key file also needs `PORTAL_NUMINA_COMPANY_ID`, the
lowercase UUID of the Numina company the key must belong to; without it the invoice path stays
withheld (below). Optional settings, refused unless the key file is set:

| Setting                       | Default                  | Meaning                           |
|-------------------------------|--------------------------|-----------------------------------|
| `PORTAL_NUMINA_API_URL`       | `https://api.numina.app` | Numina API origin, HTTPS only     |
| `PORTAL_NUMINA_SALES_ACCOUNT` | `1010`                   | Sales account for portal sales    |
| `PORTAL_NUMINA_VAT_CODE`      | `U25`                    | Sales VAT code for 25% Danish VAT |

At startup the portal opens with the invoice path withheld and checks the key in the
background with Numina's `GET /v1/me`, which needs no scope. The site serves throughout. The
key must belong to `PORTAL_NUMINA_COMPANY_ID` and hold all five scopes below. Legacy scopes
such as `read:ledger` do not count. Once Numina confirms the key, the invoice path opens and
its flag decides as before.

- **Definite refusal:** the company setting is missing or malformed, the key belongs to another
  company, a scope is missing, or Numina answers 401 (for example a revoked key) or 403 (an
  archived company). The path stays withheld until the next pod start. A key of the right
  company with `contacts:read` still serves the card path's country check, but creating or completing a
  contact for a card order also needs `contacts:write`. Without it, placing the order is refused.
- **Inconclusive check:** no answer within ten seconds, a network error, a malformed answer or
  any other status, such as 429 or 5xx. The path stays withheld and the portal asks again after
  15 seconds, doubling the wait up to 15 minutes, until Numina confirms or refuses the key.

Each failed check logs one warning with the reason (another company, the missing scope names
or the HTTP status), never the key. While withheld, the whole invoice path is closed, whatever
its flag says:

- the order form offers no invoice payment, and no invoice order can be placed;
- Pace changes and endings, and order and add-on endings, on existing invoice orders are refused;
- paid appointments on the invoice path are refused;
- the sync neither invoices monthly charges nor reads payments.

Charges for months that pass while it is withheld are recorded and invoiced once the path opens.
Everything else keeps working. Card checkout also needs its country check, which needs a key of
the right company with `contacts:read`. An unreadable or empty key file still stops
startup, as for every other projected secret.

The key belongs in the OpenBao KV-v2 `secret` mount at `apps/business-site/numina`, property
`api-key`, beside the existing `apps/business-site/public-disclosure` entry. It needs the
scopes `invoices:write`, `invoices:book`, `invoices:read`, `contacts:write` and
`contacts:read` (Numina write scopes do not include read access). The maintainer creates and
stores it; it never appears in source, logs or chat.

Before the gate is switched on, the deploy package also needs: an ExternalSecret and
read-only projection for that entry, the platform role's read permission on it, an egress
allow rule to `api.numina.app` (the package denies egress by default), and the runtime grants
below. None of these is added here.

The card path has its own false-default `portal-card-billing` flag and independent
`PORTAL_CARD_BILLING_FLAG` production setting. It is enabled only when `PORTAL_STRIPE_KEY_FILE` and
`PORTAL_STRIPE_WEBHOOK_SECRET_FILE` name projected files and `PORTAL_STRIPE_TAX_RATE` names the
VAT tax rate (`txr_…`); `PORTAL_STRIPE_API_URL` is optional, HTTPS only. In production all of
them come from the portal settings projection, and the two files are separate projected
secrets such as `/run/webapp-inputs/stripe-api-key`. Turning the flag off hides the card choice and the payment link, refuses card
orders and answers the webhook with `404`, so Stripe retries until it is on again.

Stripe secrets belong in the OpenBao KV-v2 `secret` mount at `apps/business-site/stripe`:

- property `api-key`: a **restricted** key (`rk_live_…`) with write access to Checkout Sessions,
  Subscriptions and, for companies in other EU countries, Customers. It needs read access to
  Invoices, Tax Rates, Charges and Refunds. The last two let the portal check `refund.failed`.
  Card Pace also needs write access to Prices, for a price nobody has agreed to before.
  Use an `rk_test_…` key from a Stripe sandbox for development;
- property `webhook-secret`: the `whsec_…` signing secret of a webhook endpoint at
  `https://portal.devantler.tech/stripe/webhook`, created with API version
  `2026-10-28.endive` and the events `checkout.session.completed`,
  `checkout.session.async_payment_succeeded`, `checkout.session.async_payment_failed`,
  `checkout.session.expired`, `invoice.paid`, `customer.subscription.deleted`,
  `charge.refunded`, `refund.failed`, `charge.dispute.created` and `charge.dispute.closed`.
  For an existing endpoint, deploy the release with migration v137 first. Confirm the
  restricted key can list refunds with read access to Charges and Refunds, then enable
  `refund.failed` on the webhook in Stripe.

For the invoice, the maintainer also sets up the Stripe account; none of this is a secret:

- a tax rate *Moms*, 25%, **inclusive**, country DK, whose `txr_…` ID is
  `PORTAL_STRIPE_TAX_RATE`;
- the public business details Stripe prints as the seller: legal name and address;
- the company's VAT number (DK46830385) as the account's default tax ID on invoices;
- invoice numbers that run in one sequence across the account;
- the default invoice template showing amounts without VAT, which subscription invoices use;
- the logo, icon and colors under Branding, which the invoice, Checkout and receipts use;
- no emails to customers about successful payments and finalized invoices. Stripe can only switch
  these for the whole account, so the portal sends the invoice and each customer decides. Switch
  them off only when every pod runs a release with v108.

Until Bookkeeper books Stripe payments itself, the operator drafts each payout in Numina from
Stripe's own records, split into sales, VAT and fees, and matches it with the bank line.

## Storage and privileges

Migration v16 adds `portal_orders` (SELECT/INSERT), `portal_order_charges`
(SELECT/INSERT/UPDATE, for state changes) and `portal_numina_contacts` (SELECT/INSERT) after
unchanged v1–v15. Migration v17 adds `portal_card_checkouts` (SELECT/INSERT/UPDATE, for state changes)
and `portal_stripe_events` (SELECT/INSERT). The migration grants exactly these to the runtime
role. Migration v18 adds `portal_order_ends`, `portal_card_cancellations` and
`portal_charge_reversals` (SELECT/INSERT each). Migration v108 adds `portal_invoice_mails` (SELECT/INSERT/UPDATE, for the
state of each email). Migration v110 adds columns only. Migration v111 adds `portal_card_money` (SELECT/INSERT).
Migration v138 adds `portal_earlier_order_ends` and `portal_earlier_card_cancellations` (SELECT/INSERT each).
The runtime refuses to start if it can change orders, the contact map, Stripe events, order ends, cancellations or reversals,
or delete, truncate or pass on access to any billing table, directly or through another role.
Until a gate is switched on, the tables stay empty.

## Customers in other EU countries

The false-default `portal-eu-sales` flag (`PORTAL_EU_SALES_FLAG`) lets customers in the other 26 EU
countries order, by card only. It also needs the card path. Switch it on only when every pod runs a
release with v110: an older one would settle an order without VAT as if VAT were included. While it is
off, the portal starts no new payment, also not for an order already placed. It does not stop payments
that Stripe already has: an open payment page can still be completed, and running subscriptions keep
charging. End those in the portal or in Stripe. A country already saved
stays, but nobody can choose another EU country. From the first saved EU country on, also without an
order, go back only to a release with v110: an older contact form cannot keep the country and the VAT
number together. The customer chooses the country in the
contact details; the portal decides the VAT from those details and stores the decision with the
order (`portal_orders.vat_treatment`, migration v110):

| Customer                     | Treatment    | Amounts                                                   |
|------------------------------|--------------|-----------------------------------------------------------|
| Denmark                      | `danish`     | the quote's prices, 25% Danish VAT included               |
| EU, without a VAT number     | `eu-private` | the same as Denmark, up to a yearly limit                 |
| EU company, valid VAT number | `eu-reverse` | the quote's prices without VAT; the buyer accounts for it |

- **VAT numbers** are checked with the European Commission's VIES before the order page shows prices
  without VAT. A valid answer is reused for an hour. An invalid number, or no answer from VIES, stops
  the order. The company name, time and VIES reference are stored with the order as evidence, and
  the operator sees them on the request. VIES proves that a number is registered, not that the customer
  may use it, and several countries do not return a name. So compare the name with the customer before
  starting the work. Only invited customers can order, on a quote the operator has shared.
- **Private customers** pay Danish VAT only while such sales stay under EUR 10,000 a year without VAT
  (momsloven § 21 e). The portal stops at DKK 70,000 without VAT, counting a full year of every running
  subscription, and logs a warning from three quarters. To sell more, register for the EU One Stop
  Shop and build VAT for each country first. Sales outside the portal are not counted.
  An unpaid one-time price holds its room until it is paid or withdrawn, because the customer can still pay it.
  After a withdrawal or the end of monthly billing, the room stays taken while Stripe can still charge: until it
  closes the payment page, or confirms the end of the subscription. After a withdrawal, one month stays taken for
  two more days, because a renewal can already be on its way.
- **Prices without VAT** must be whole kroner. A quote that does not divide, or whose terms mention
  VAT without excluding it, tells the customer to write instead.
- **Stripe** gets a customer with `tax_exempt=reverse`, the VAT number and an invoice footer with the
  reverse charge statement, and no tax rate. All the order's payments use the same customer.
  If the order has no saved customer ID yet, checkout looks through the Stripe customer list for
  that order before creating a customer. A temporary or incomplete lookup makes checkout ask the
  customer to retry. If Stripe explicitly denies access to the list on the first request, live
  checkout can still create a customer. With that access denied, it cannot recover a customer
  whose creation succeeded but whose response was lost.
- **Numina** gets a contact with the country and VAT number. A linked contact must agree with the
  order's country, and for a company with its VAT number.
- **The form** carries the treatment the customer saw. If it changed since, nothing is ordered and the
  page shows the new prices.
- Appointments, invoices and buying Pace stay for customers in Denmark. For Pace on an
  existing order, the project page and the purchase both check the current billing country
  against the order. A linked billing contact can cover a missing country on an older
  Danish order only while the original contact is at revision one. After any edit, a
  blank country could mean a customer cleared a previous address. The customer must
  then save Denmark as the billing country before buying a new plan.
  Customers can still end Pace or retry a decision already recorded.

A sale to an EU company is reported each month in *EU-salg uden moms*, as a service (rubrik B), with
Numina's VAT code `UEUY`. The bookkeeping of card payments does this, not the portal.

## Tests

`TestInvoiceBilling*` run the real HTTP journey, the real database and the real Numina client
against an in-memory Numina with its documented retry rules: order placement and retries, a
refused second path, creation, booking and sending once, an unmatched payment that does not
settle, a matched one that does, the next month's invoice, a lost create reply found by its
memo, a foreign customer held even with a Danish draft, an operator's replacement invoice
followed, a sandbox that cannot email, and the closed gate.
The tests in `contact_billing_test.go` place first card and invoice orders with no operator step,
and refuse the contacts the portal must not use. `TestPrivateCard*` send genuinely signed events to the real HTTPS handler and a fake Stripe
API: one-off and subscription Checkout shapes, a forged signature, an unpaid then
asynchronously paid session, a replayed event, an early subscription invoice retried after
completion, a foreign subscription ignored, a monthly invoice, a wrong amount, a session past
its expiry time kept until Stripe expires it, a failed payment restarted even when its unpaid
completion arrives late, and the closed gate. The order-end tests cover an invoice order that
stops after its last month, refused and repeated end forms, a card subscription ended at its next
renewal after a failed first request, a refund and a dispute that stop funding, another
integration's refund ignored, and a subscription Stripe ended on its own. `internal/numina` and `internal/stripe` test the clients. Real Numina
sandbox and Stripe test-mode proof against the real services are launch steps.

## Agent rules

What a change to this area must preserve. [AGENTS.md](AGENTS.md#area-rules) indexes the other areas
and the rules every area shares.

v16 appends orders, per-period charges and the Numina contact map after unchanged
v1–v15. Orders and the contact map are SELECT/INSERT; charges
add UPDATE for their state. Every step requires the acceptance gates plus false-default
`portal-invoice-billing`, explicitly configured in production by
`PORTAL_INVOICE_BILLING_FLAG`. Record a charge's identity
before any Numina call, find a lost creation by its memo before retrying, settle only on
`paid` with nothing outstanding, and hold what the path must not decide (no contact
profile, a customer outside Denmark; other EU countries order by card). The Numina key never reaches logs or diagnostics.
v17 appends the card path's Checkout Sessions and applied Stripe events. The false-default
`portal-card-billing` gate has the independent production setting
`PORTAL_CARD_BILLING_FLAG`. Fund a card order only from a
signature-verified webhook for its exact Checkout Session or subscription invoice and amount,
apply each event once, never from a browser return, and never also invoice it in Numina. The
webhook alone bypasses sessions and CSRF; keep its body bound and signature check first.
v18 appends order ends, Stripe-confirmed subscription ends and charge reversals, each
SELECT/INSERT only. Never bill after an order's last month, count a refunded or disputed charge
as funding, or trust a reversal or end that does not resolve to the portal's own stored session,
invoice or subscription. v19 binds every new work approval to its order's settled funding charge,
never refunded or disputed, through composite keys; earlier approvals keep their invoice binding. v20
adds the client as an order end's source: the client ends monthly billing after the current
month, recorded once with the client's identity under the request's client lock. v21 records
a client's withdrawal and Stripe's confirmed end of its card subscription, both
SELECT/INSERT only; a withdrawn order is never billed or charged again and funds no work
approval, and its subscription end takes precedence over one scheduled earlier. v22 records
the start timing, dated with the order. Historical orders without the client's request to
start early require the withdrawal period to end before approval. After a withdrawal that
followed an early start, the operator records the amount owed once. A completion record
ends the right of withdrawal. v23 queues
the order confirmation and withdrawal receipt with what causes them and sends them through the
site's SES sender (`BILLING.md`, *Emails*), SELECT/INSERT only. v108 queues one invoice email per
paid card charge, with UPDATE for its state. Send it only as the customer chose, record the attempt
before making it, and never send the API key with the PDF download. v110 records each order's VAT
treatment. Decide it only from the saved billing details, take 25% VAT out only after VIES confirmed
the exact VAT number, keep that check with the order, refuse the order when VIES does not answer, and
never let an order use a treatment the customer was not shown. v111 records card payments that pay for
nothing and what Stripe has refunded, SELECT/INSERT only; they tell the operator what to return and never fund an order. The exclusive
`--retention-purge` job deletes a former client's records 3 years after their last membership
ended (`identity.RetentionYears`), as the migration role; never give the runtime DELETE for it.

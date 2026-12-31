package identity

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/stripe"
	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

// StripeAPI is the part of the Stripe client the card path uses.
type StripeAPI interface {
	CreateCheckout(ctx context.Context, key string, checkout stripe.Checkout) (stripe.Session, error)
	ExpireCheckout(ctx context.Context, session string) error
	SaveReverseChargeCustomer(ctx context.Context, key, id string, customer stripe.ReverseChargeCustomer) (string, error)
	PaymentReferences(ctx context.Context, paymentIntent string) ([]string, error)
	ListChargeRefunds(ctx context.Context, charge string) ([]stripe.Refund, error)
	CancelSubscriptionAt(ctx context.Context, subscription string, at time.Time) (time.Time, error)
	CancelSubscriptionNow(ctx context.Context, subscription string) (time.Time, error)
	GetInvoice(ctx context.Context, id string) (stripe.Invoice, error)
	CheckoutInvoice(ctx context.Context, session string) (string, error)
	InvoicePDF(ctx context.Context, invoice stripe.Invoice) ([]byte, error)
	GetTaxRate(ctx context.Context, id string) (stripe.TaxRate, error)
	RemoveSubscriptionAddon(ctx context.Context, subscription, addon string) error
}

// CardBilling configures the card and MobilePay path (ADR 0030, #553).
// TaxRate is the Stripe Dashboard's inclusive 25% Danish VAT rate, so the
// invoice Stripe issues for each payment is a full VAT invoice.
type CardBilling struct {
	Stripe        StripeAPI
	WebhookSecret string
	TaxRate       string
	Now           func() time.Time
}

// EnableCardBilling supplies the Stripe client. The false-default
// portal-card-billing gate still decides whether anything happens.
func (s *Foundation) EnableCardBilling(cfg CardBilling) error {
	if cfg.Stripe == nil || cfg.WebhookSecret == "" || !strings.HasPrefix(cfg.TaxRate, "txr_") || cfg.Now == nil {
		return errors.New("card billing is not configured")
	}
	s.cards.Store(&cfg)
	return nil
}

// errVATRate refuses Checkout while the configured tax rate is not an active,
// inclusive 25% rate. An exclusive rate would add VAT on top of the agreed
// price, and any other percentage would put the wrong VAT on the invoice.
var errVATRate = errors.New("card billing: the Stripe tax rate is not inclusive 25% VAT")

// confirmVATRate reads the configured tax rate from Stripe until it is
// confirmed once, before any Checkout uses it.
func (s *Foundation) confirmVATRate(ctx context.Context, cfg *CardBilling) error {
	if confirmed := s.vatRate.Load(); confirmed != nil && *confirmed == cfg.TaxRate {
		return nil
	}
	rate, err := cfg.Stripe.GetTaxRate(ctx, cfg.TaxRate)
	if err != nil {
		return err
	}
	if !rate.Active || !rate.Inclusive || rate.Percentage != 25 {
		log.Printf("portal: the Stripe tax rate is not an active inclusive 25%% rate")
		return errVATRate
	}
	s.vatRate.Store(&cfg.TaxRate)
	return nil
}

func (s *Foundation) cardBilling() *CardBilling { return s.cards.Load() }

// cardBillingReady is the false-default gate for card orders, their Checkout
// links and the Stripe webhook. It has no environment mapping.
func (s *Foundation) cardBillingReady(ctx context.Context) bool {
	if s.cardBilling() == nil || !s.acceptanceReady(ctx) {
		return false
	}
	enabled, err := s.flags.BooleanValue(ctx, "portal-card-billing", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled && s.ready(ctx)
}

// orderCheckout is a card order's latest Checkout Session for one purpose:
// "one-time" (card or MobilePay, paid now) or "monthly" (a card subscription).
type orderCheckout struct {
	Purpose, URL, State string
	MonthlyPeriod       string
	UpdatedAt           time.Time
}

// Open reports a Checkout the client can still complete.
func (c orderCheckout) Open() bool { return c.State == "open" }

// Replaceable reports a Checkout Stripe has said can no longer be completed:
// it expired or its asynchronous payment failed. Stripe never expires a
// completed session, so a replacement never runs beside a payable attempt.
func (c orderCheckout) Replaceable() bool { return c.State == "closed" }

// cardPurposes are the Checkout Sessions a card order needs, in display order.
func cardPurposes(oneTime, monthly int64) []string {
	var purposes []string
	if oneTime > 0 {
		purposes = append(purposes, "one-time")
	}
	if monthly > 0 {
		purposes = append(purposes, "monthly")
	}
	return purposes
}

// cardPaymentMethods describes the methods available for these Stripe sessions.
func cardPaymentMethods(lang string, oneTime, monthly int64) string {
	card, wallet, processor, recurring := "Card", " or MobilePay", " through Stripe", " (monthly amounts by card only)"
	if lang == "da" {
		card, wallet, processor, recurring = "Kort", " eller MobilePay", " via Stripe", " (månedlige beløb kun med kort)"
	}
	if oneTime > 0 {
		card += wallet
	}
	card += processor
	if oneTime > 0 && monthly > 0 {
		card += recurring
	}
	return card
}

// latestCheckout returns the newest session for one purpose. Only Stripe's
// own events close a session; its local expiry time is not enough, because a
// completion just before it may still be on its way.
func (s *Foundation) latestCheckout(ctx context.Context, order, purpose string) (orderCheckout, int, error) {
	c := orderCheckout{Purpose: purpose}
	var attempt int
	err := s.pool.QueryRow(ctx, `SELECT url,state,attempt,updated_at FROM portal_card_checkouts WHERE order_id=$1 AND purpose=$2 ORDER BY attempt DESC LIMIT 1`, order, purpose).Scan(&c.URL, &c.State, &attempt, &c.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return orderCheckout{Purpose: purpose, State: "closed"}, 0, nil
	}
	if err != nil {
		return orderCheckout{}, 0, errTriageStorage
	}
	return c, attempt, nil
}

// readCheckouts returns a card order's latest session for each purpose it needs.
func (s *Foundation) readCheckouts(ctx context.Context, o projectOrder) ([]orderCheckout, error) {
	var result []orderCheckout
	for _, purpose := range cardPurposes(o.OneTimeMinor, o.MonthlyMinor) {
		c, _, err := s.latestCheckout(ctx, o.ID, purpose)
		if err != nil {
			return nil, err
		}
		if purpose == "monthly" && o.End != nil && c.State != "paid" {
			// An ended order offers no new subscription.
			continue
		}
		if purpose == "monthly" && c.State == "paid" {
			// Giving notice does not undo earlier changes of price.
			// Once billing stops, keep showing the final month's amount.
			month := o.renewalMonth(s.orderBillingNow(o))
			if o.End != nil && month.After(o.End.LastMonth) {
				month = o.End.LastMonth
			}
			c.MonthlyPeriod = monthPeriod(month)
		}
		result = append(result, c)
	}
	return result, nil
}

// firstAnchor is the subscription's first charge: 00:00 UTC on the 1st of the
// order's first billed month, or of the next month once that has begun. Stripe
// renews on the anchor's UTC day, so a UTC midnight keeps every renewal on the
// 1st; in Copenhagen that is 01:00 or 02:00 on the same day.
func firstAnchor(monthlyFrom, now time.Time) time.Time {
	anchor := time.Date(monthlyFrom.Year(), monthlyFrom.Month(), 1, 0, 0, 0, 0, time.UTC)
	for !anchor.After(now) {
		anchor = anchor.AddDate(0, 1, 0)
	}
	return anchor
}

// ensureCheckouts creates a Checkout Session for every purpose whose latest
// session is closed or missing. Sessions that are open, processing or paid are
// kept. A browser return is never proof of payment; only the signed webhook
// funds the order.
func (s *Foundation) ensureCheckouts(ctx context.Context, order, portal, lang string) error {
	return s.startCheckouts(ctx, order, portal, lang, false)
}

// Two payment purposes can each need a contact check and three Stripe calls.
// The reservation outlasts their shared deadline so a stopped process cannot
// keep the order reserved indefinitely.
const checkoutPreparationTimeout = 4 * time.Minute

// startCheckouts with missingOnly leaves out every purpose that has had a session.
func (s *Foundation) startCheckouts(ctx context.Context, order, portal, lang string, missingOnly bool) error {
	if !s.cardBillingReady(ctx) {
		return ErrDenied
	}
	ctx, cancel := context.WithTimeout(ctx, checkoutPreparationTimeout)
	defer cancel()
	var o projectOrder
	var requestID, client, email string
	var ended, withdrawn bool
	var place *int
	var l launchPlace
	var quote projectProposal
	err := s.pool.QueryRow(ctx, `SELECT o.id,o.request_id,o.client_id,o.one_time_minor,o.monthly_minor,o.monthly_from,p.scope,coalesce(c.email,''),EXISTS (SELECT 1 FROM portal_order_ends e WHERE e.order_id=o.id),EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=o.id),
 l.place,coalesce(l.percent,0),coalesce(l.list_minor,0),coalesce(l.discount_minor,0),
 coalesce(p.service_kind,''),coalesce(p.catalogue_one_time_minor,0),p.one_time_minor,coalesce(p.catalogue_monthly_minor,0),p.monthly_minor,o.vat_treatment,o.vat_country,o.vat_number
 FROM portal_orders o JOIN portal_proposal_acceptances a ON a.id=o.acceptance_id JOIN portal_proposals p ON p.request_id=a.request_id AND p.version=a.proposal_version
 LEFT JOIN portal_contacts c ON c.client_id=o.client_id LEFT JOIN portal_launch_places l ON l.order_id=o.id WHERE o.id=$1 AND o.collection='card'`, order).
		Scan(&o.ID, &requestID, &client, &o.OneTimeMinor, &o.MonthlyMinor, &o.MonthlyFrom, &quote.Scope, &email, &ended, &withdrawn, &place, &l.Percent, &l.ListMinor, &l.DiscountMinor,
			&quote.Service.Kind, &quote.CatalogueOneTimeMinor, &quote.OneTimeMinor, &quote.CatalogueMonthlyMinor, &quote.MonthlyMinor,
			&o.VAT.Treatment, &o.VAT.Country, &o.VAT.Number)
	if place != nil {
		l.Place = *place
		o.Launch = &l
	}
	if err != nil {
		return errTriageStorage
	}
	if withdrawn {
		// A withdrawn order is never paid again.
		return nil
	}
	if ended {
		// No new subscription after the order's monthly billing has ended.
		o.MonthlyMinor = 0
	}
	if lang != "da" {
		lang = "en"
	}
	// Only the text on the page follows the success address; it funds nothing.
	back := portal + "/requests/" + requestID + "?lang=" + lang
	o.Addons, err = readOrderAddons(ctx, s.pool, o.ID)
	if err != nil {
		return err
	}
	// Reserve the order before looking up its pages or customer. This covers
	// foreground requests and recovery in every replica without keeping a
	// connection checked out while the providers answer.
	token := secret()
	reservation, err := s.pool.Exec(ctx, `INSERT INTO portal_card_checkout_preparations(order_id,token,reserved_until)
 VALUES($1,$2,clock_timestamp()+make_interval(secs=>$3))
 ON CONFLICT(order_id) DO UPDATE SET token=excluded.token,reserved_until=excluded.reserved_until
 WHERE portal_card_checkout_preparations.reserved_until<=clock_timestamp()`,
		o.ID, token, (checkoutPreparationTimeout + 30*time.Second).Seconds())
	if err != nil {
		return errTriageStorage
	}
	if reservation.RowsAffected() == 0 {
		return nil
	}
	defer func() {
		cleanup, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer done()
		if _, err := s.pool.Exec(cleanup, `UPDATE portal_card_checkout_preparations SET reserved_until=clock_timestamp()
 WHERE order_id=$1 AND token=$2`, o.ID, token); err != nil {
			log.Print("portal: card checkout preparation could not be released")
		}
	}()
	cfg := s.cardBilling()
	for _, purpose := range cardPurposes(o.OneTimeMinor, o.MonthlyMinor) {
		latest, attempt, err := s.latestCheckout(ctx, o.ID, purpose)
		if err != nil {
			return err
		}
		if !latest.Replaceable() || missingOnly && attempt > 0 {
			continue
		}
		if !s.cardCountryConfirmed(ctx, s.pool, client, o.VAT) || !s.saleOpen(ctx, o.VAT) {
			return ErrDenied
		}
		checkout := o.cardCheckout(quote, purpose, lang, email, back, cfg)
		if err := s.chargeVAT(ctx, cfg, client, o, lang, &checkout); err != nil {
			return err
		}
		// EU sales can be switched off while Numina or Stripe answers.
		if !s.saleOpen(ctx, o.VAT) {
			return ErrDenied
		}
		attempt++
		// Each try has its own key: Stripe caches a failed reply, even a 500,
		// under its key, so a fixed key could never recover. A session whose
		// reply was lost was never shown to anyone and only expires.
		created, err := cfg.Stripe.CreateCheckout(ctx, "portal-"+o.ID+"-"+purpose+"-checkout-"+strconv.Itoa(attempt)+"-"+secret(), checkout)
		if err != nil {
			return err
		}
		if _, err = s.pool.Exec(ctx, `INSERT INTO portal_card_checkouts(session_id,order_id,purpose,attempt,url,expires_at,customer_id) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`,
			created.ID, o.ID, purpose, attempt, created.URL, time.Unix(created.ExpiresAt, 0), checkout.Customer); err != nil {
			return errTriageStorage
		}
	}
	return nil
}

// cardCheckout builds the same payment page for a stored order and for the
// sandbox check. A reverse charge customer is attached before sending it.
func (o projectOrder) cardCheckout(quote projectProposal, purpose, lang, email, back string, cfg *CardBilling) stripe.Checkout {
	checkout := stripe.Checkout{
		Mode: "payment", TaxRate: cfg.TaxRate, ClientReference: o.ID, CustomerEmail: deliveryEmail(email),
		Locale: lang, SuccessURL: back + "&paid=" + purpose, CancelURL: back,
		Metadata: map[string]string{"portal_order": o.ID}, Private: o.VAT.Treatment == vatEUPrivate,
	}
	if o.VAT.Reverse() {
		checkout.TaxRate, checkout.CustomerEmail = "", ""
		checkout.InvoiceFooter = o.VAT.invoiceFooter(lang)
	}
	name := invoiceLine(quote.Scope)
	if purpose == "monthly" {
		// Nothing is charged before the anchor. MobilePay has no recurring use.
		checkout.Mode = "subscription"
		checkout.BillingCycleAnchor = firstAnchor(o.MonthlyFrom, cfg.Now())
		name = discountLine(name, lang, o.agreedDiscount(quote.MonthlyDiscount()), nil)
		checkout.Lines = checkoutLines(name, periodMonthly(o.MonthlyMinor, o.Addons, "monthly"), periodAddons(o.Addons, "monthly"), lang, true)
	} else {
		name = discountLine(name, lang, o.agreedDiscount(quote.OneTimeDiscount()), o.Launch)
		checkout.Lines = checkoutLines(name, o.OneTimeMinor, periodAddons(o.Addons, "acceptance"), lang, false)
	}
	return checkout
}

// stripeWebhook funds card orders from signature-verified Stripe events only.
// Each event is processed once; a failed step returns 500 so Stripe retries.
func (b *browser) stripeWebhook(w http.ResponseWriter, r *http.Request) {
	s := b.foundation
	if r.Method != http.MethodPost || !s.cardBillingReady(r.Context()) {
		http.NotFound(w, r)
		return
	}
	payload, err := io.ReadAll(io.LimitReader(r.Body, 256<<10+1))
	if err != nil || len(payload) > 256<<10 {
		http.Error(w, "Invalid event", http.StatusBadRequest)
		return
	}
	cards := s.cardBilling()
	if stripe.VerifySignature(payload, r.Header.Get("Stripe-Signature"), cards.WebhookSecret, cards.Now()) != nil {
		http.Error(w, "Invalid signature", http.StatusBadRequest)
		return
	}
	var event stripe.Event
	if err := json.Unmarshal(payload, &event); err != nil || event.ID == "" || event.Type == "" {
		http.Error(w, "Invalid event", http.StatusBadRequest)
		return
	}
	if err := s.handleStripeEvent(r.Context(), event); err != nil {
		// Stripe retries the event and shows it as failed in its Dashboard.
		log.Print("portal: a card billing event was not processed")
		http.Error(w, "Event not processed", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// handleStripeEvent records the event and applies it in one transaction, so a
// retried event is either fully applied once or not at all. A refund or dispute
// is first matched to its charge through Stripe, outside the transaction.
func (s *Foundation) handleStripeEvent(ctx context.Context, event stripe.Event) error {
	var reversal *cardReversal
	switch event.Type {
	case "charge.refunded", "refund.failed", "charge.dispute.created", "charge.dispute.closed":
		var err error
		if reversal, err = s.resolveReversal(ctx, event); err != nil {
			return err
		}
	}
	var subscription string
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errTriageStorage
	}
	defer rollbackProposalWrite(ctx, tx)
	tag, err := tx.Exec(ctx, `INSERT INTO portal_stripe_events(id,type) VALUES($1,$2) ON CONFLICT(id) DO NOTHING`, event.ID, event.Type)
	if err != nil {
		return errTriageStorage
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	switch event.Type {
	case "checkout.session.completed", "checkout.session.async_payment_succeeded", "checkout.session.expired", "checkout.session.async_payment_failed":
		var session stripe.Session
		if json.Unmarshal(event.Data.Object, &session) != nil || session.ID == "" {
			return errors.New("card billing: malformed session")
		}
		err = applyCheckoutEvent(ctx, tx, event.Type, session)
		subscription = session.Subscription
		if err == nil && subscription != "" {
			// Before the event counts as processed, so Stripe retries it.
			err = s.removeEndedAddons(ctx, tx, subscription)
		}
	case "invoice.paid":
		err = applySubscriptionInvoicePaid(ctx, tx, event.Data.Object)
	case "customer.subscription.deleted":
		err = applySubscriptionDeleted(ctx, tx, event.Data.Object)
	case "charge.refunded", "refund.failed":
		if reversal != nil {
			var amount int64
			amount, err = s.reconcileCardRefund(ctx, tx, event.ID, reversal)
			if err == nil && event.Type == "charge.refunded" && amount > 0 {
				reversal.Minor = amount
				err = applyReversal(ctx, tx, reversal)
			}
		}
	case "charge.dispute.created", "charge.dispute.closed":
		err = applyReversal(ctx, tx, reversal)
	}
	if err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return errTriageStorage
	}
	if subscription != "" {
		// An order ended before its subscription completed ends it now.
		return s.scheduleSubscriptionEnd(ctx, subscription)
	}
	return nil
}

type cardOrder struct {
	ID                         string
	VAT                        saleVAT
	OneTimeMinor, MonthlyMinor int64
}

// cardCheckoutBy finds the card order and purpose behind one of the portal's
// own sessions, by session or subscription ID, locking that session's row.
// column is one of two fixed names.
func cardCheckoutBy(ctx context.Context, tx pgx.Tx, column, value string) (cardOrder, string, error) {
	var o cardOrder
	var purpose string
	if column != "session_id" && column != "subscription_id" {
		return o, "", errTriageStorage
	}
	err := tx.QueryRow(ctx, `SELECT o.id,o.one_time_minor,o.monthly_minor,o.vat_treatment,c.purpose FROM portal_card_checkouts c JOIN portal_orders o ON o.id=c.order_id WHERE c.`+column+`=$1 AND o.collection='card' FOR UPDATE OF c`, value).Scan(&o.ID, &o.OneTimeMinor, &o.MonthlyMinor, &o.VAT.Treatment, &purpose)
	return o, purpose, err
}

// settleCardCharge records a funded period for a card order. The amount must
// equal the order's amount for that period exactly, in DKK.
func settleCardCharge(ctx context.Context, tx pgx.Tx, sale saleVAT, order, period, reference string, paid, want int64, currency string) error {
	if currency != "dkk" || paid != want || want <= 0 {
		log.Printf("portal: card billing amount mismatch for period %s", period)
		return recordUnfunded(ctx, tx, order, reference, period, paid, currency)
	}
	net, vat, ok := sale.split(want)
	if !ok {
		return errors.New("card billing: amount has no exact net")
	}
	tag, err := tx.Exec(ctx, `INSERT INTO portal_order_charges(order_id,period,identity,gross_minor,net_minor,vat_minor,state,provider_ref,settled_at) VALUES($1,$2,$3,$4,$5,$6,'settled',$7,clock_timestamp())
ON CONFLICT(order_id,period) DO UPDATE SET state='settled',provider_ref=excluded.provider_ref,settled_at=coalesce(portal_order_charges.settled_at,excluded.settled_at),updated_at=clock_timestamp() WHERE portal_order_charges.state<>'settled'`,
		order, period, "portal-"+order+"-"+period, want, net, vat, reference)
	if err != nil {
		return errTriageStorage
	}
	if tag.RowsAffected() == 0 {
		// The conflicting charge is locked by the upsert. A second event
		// for its payment is harmless, but another payment must go back.
		var same bool
		if err := tx.QueryRow(ctx, `SELECT provider_ref=$3 FROM portal_order_charges WHERE order_id=$1 AND period=$2`, order, period, reference).Scan(&same); err != nil {
			return errTriageStorage
		}
		if !same {
			return recordUnfunded(ctx, tx, order, reference, "", paid, currency)
		}
		return nil
	}
	return queueInvoiceMail(ctx, tx, order, period)
}

// recordUnfunded keeps a payment that pays for nothing, so that the operator returns
// it. period is what stays unpaid because of it, or empty.
func recordUnfunded(ctx context.Context, tx pgx.Tx, order, reference, period string, paid int64, currency string) error {
	if paid <= 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `INSERT INTO portal_card_money(order_id,reference,kind,amount_minor,currency,period) VALUES($1,$2,'unfunded',$3,$4,$5) ON CONFLICT DO NOTHING`, order, reference, paid, currency, period); err != nil {
		return errTriageStorage
	}
	return nil
}

// applyCheckoutEvent moves one of the portal's sessions through its states.
// Sessions are never forgotten when replaced, so a delayed event still finds
// its own order; a session the portal did not create is ignored.
func applyCheckoutEvent(ctx context.Context, tx pgx.Tx, kind string, session stripe.Session) error {
	o, purpose, err := cardCheckoutBy(ctx, tx, "session_id", session.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return errTriageStorage
	}
	setState := func(state, subscription string, from ...string) error {
		if _, err := tx.Exec(ctx, `UPDATE portal_card_checkouts SET state=$2,subscription_id=coalesce(nullif($3,''),subscription_id),updated_at=clock_timestamp() WHERE session_id=$1 AND state=ANY($4)`, session.ID, state, subscription, from); err != nil {
			return errTriageStorage
		}
		return nil
	}
	switch kind {
	case "checkout.session.expired", "checkout.session.async_payment_failed":
		// Retire the attempt so the client can start a new one.
		return setState("closed", "", "open", "processing")
	case "checkout.session.completed":
		if purpose == "monthly" {
			// The subscription's months are funded by their own invoices.
			return setState("paid", session.Subscription, "open", "processing", "closed")
		}
		if session.PaymentStatus != "paid" {
			// An asynchronous method has not settled yet. A failure that
			// arrived first stays final, so the client can start again.
			return setState("processing", "", "open")
		}
	}
	if purpose != "one-time" || session.Mode != "payment" || session.PaymentStatus != "paid" {
		return nil
	}
	// A second event for the same payment can arrive after it was
	// returned. Keep the closed session replaceable in that case.
	var recorded bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM portal_card_money WHERE reference=$1 AND kind='unfunded')`, session.ID).Scan(&recorded); err != nil {
		return errTriageStorage
	}
	if recorded {
		return nil
	}
	if err := setState("paid", "", "open", "processing", "closed"); err != nil {
		return err
	}
	return settleCardCharge(ctx, tx, o.VAT, o.ID, "acceptance", session.ID, session.AmountTotal, o.OneTimeMinor, session.Currency)
}

// applySubscriptionInvoicePaid funds the month a subscription renewal paid for.
func applySubscriptionInvoicePaid(ctx context.Context, tx pgx.Tx, raw json.RawMessage) error {
	var invoice stripe.Invoice
	if err := json.Unmarshal(raw, &invoice); err != nil || invoice.ID == "" {
		return errors.New("card billing: malformed invoice")
	}
	subscription := invoice.SubscriptionID()
	if subscription == "" || invoice.BillingReason != "subscription_cycle" {
		return nil
	}
	o, _, err := cardCheckoutBy(ctx, tx, "subscription_id", subscription)
	if errors.Is(err, pgx.ErrNoRows) {
		// Not ours unless it carries the portal's order marker. Events are
		// unordered: a portal subscription whose Checkout completion has not
		// arrived yet fails, so Stripe retries this event later.
		if invoice.Parent.SubscriptionDetails.Metadata["portal_order"] == "" {
			return nil
		}
		return errors.New("card billing: subscription not yet known")
	}
	if err != nil {
		return errTriageStorage
	}
	created := time.Unix(invoice.Created, 0)
	period := monthPeriod(billingMonth("card", created))
	var settled, after bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM portal_order_charges WHERE order_id=$1 AND provider_ref=$3 AND state='settled'),
 EXISTS (SELECT 1 FROM `+effectiveOrderEnds+` WHERE order_id=$1 AND to_char(last_month,'YYYY-MM') < $2) OR EXISTS (SELECT 1 FROM portal_order_withdrawals WHERE order_id=$1)`, o.ID, period, invoice.ID).Scan(&settled, &after); err != nil {
		return errTriageStorage
	}
	if settled {
		// Stripe can report one payment in several events. It already funds its
		// month, also when the order has ended or been withdrawn since.
		return nil
	}
	if after {
		// Stripe should not charge after the end or a withdrawal; such a month
		// never funds the order, and the operator returns it.
		log.Printf("portal: card renewal after the order's end or withdrawal")
		return recordUnfunded(ctx, tx, o.ID, invoice.ID, "", invoice.AmountPaid, invoice.Currency)
	}
	var expected int64
	var pendingPace string
	// Pace that Stripe did not drop before this renewal is still on its invoice.
	// Price the month as agreed just before that withdrawal; the operator refunds it.
	observed := created
	var withdrawn *time.Time
	if err := tx.QueryRow(ctx, `SELECT min(w.withdrawn_at) FROM portal_card_pace_reversions r
 JOIN portal_pace_withdrawals w ON w.change_id=r.change_id JOIN portal_pace_agreements p ON p.id=r.change_id
 LEFT JOIN portal_card_pace_reversion_applications a ON a.change_id=r.change_id
 WHERE p.order_id=$1 AND (to_char(r.renew_month,'YYYY-MM')>$2 OR a.change_id IS NULL OR a.applied_at>$3) AND w.withdrawn_at<=$3`, o.ID, period, created).Scan(&withdrawn); err != nil {
		return errTriageStorage
	}
	if withdrawn != nil {
		observed = withdrawn.Add(-time.Microsecond)
	}
	// Match portal_pace_pricing at the invoice's creation time. An agreement
	// without an early start also needs its receipt by then.
	var ended *time.Time
	if err := tx.QueryRow(ctx, `SELECT price.gross_minor,coalesce(latest.pending,''),latest.ended
 FROM public.portal_pace_pricing($1,$2,$3) price LEFT JOIN LATERAL (
 SELECT CASE WHEN a.change_id IS NULL THEN i.change_id END AS pending,
  CASE WHEN p.addon_id='pace-none' THEN p.accepted_at END AS ended
 FROM portal_pace_agreements p
 LEFT JOIN portal_pace_notice_receipts n ON n.change_id=p.id
 LEFT JOIN portal_card_pace_intents i ON i.change_id=p.id
 LEFT JOIN portal_card_pace_applications a ON a.change_id=i.change_id
 WHERE p.order_id=$1 AND p.accepted_at<=$3
 AND (NOT p.notice_required OR p.early_start_at IS NOT NULL OR (n.acknowledged_at<=$3 AND n.withdrawal_ends_at<=$3))
 AND to_char(CASE WHEN p.early_start_at IS NULL THEN coalesce(n.effective_month,p.effective_month) ELSE p.effective_month END,'YYYY-MM')<=$2
 AND NOT EXISTS (SELECT 1 FROM portal_pace_withdrawals w WHERE w.change_id=p.id AND w.withdrawn_at<=$3)
 ORDER BY p.accepted_at DESC,p.id COLLATE "C" DESC LIMIT 1
 ) latest ON true`,
		o.ID, period, observed).Scan(&expected, &pendingPace, &ended); err != nil {
		return errTriageStorage
	}
	// Stripe can issue the old bill before it processes an end. Only that
	// exact bill can fund hosting. The operator returns its Pace line.
	if ended != nil && withdrawn == nil && invoice.AmountPaid > expected {
		// An accepted change may never have reached Stripe, or Stripe has it and the
		// reply was lost. The old bill therefore has the last change that Stripe
		// confirmed, or one accepted between that change and the end.
		var billed bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM portal_pace_agreements next,
 LATERAL public.portal_pace_pricing($1,$2,next.accepted_at-interval '1 microsecond') previous
 WHERE next.order_id=$1 AND next.accepted_at<=$3 AND previous.gross_minor=$4
 AND next.accepted_at>coalesce((SELECT max(p.accepted_at) FROM portal_pace_agreements p
  JOIN portal_card_pace_applications a ON a.change_id=p.id
  WHERE p.order_id=$1 AND p.accepted_at<$3
  AND NOT EXISTS (SELECT 1 FROM portal_pace_withdrawals w WHERE w.change_id=p.id AND w.withdrawn_at<=$5)),'-infinity'))`,
			o.ID, period, ended, invoice.AmountPaid, created).Scan(&billed); err != nil {
			return errTriageStorage
		}
		if billed {
			expected, pendingPace = invoice.AmountPaid, ""
		}
	}
	if withdrawn != nil || pendingPace != "" {
		// Stripe charged the month with the withdrawn change or, when only the
		// confirmation is missing, already without it.
		var undone, without bool
		if err := tx.QueryRow(ctx, `SELECT coalesce(bool_or(r.change_id=$3),false),coalesce(bool_or(q.gross_minor=$4),false)
 FROM portal_card_pace_reversions r JOIN portal_pace_agreements p ON p.id=r.change_id
 JOIN portal_pace_withdrawals w ON w.change_id=r.change_id, LATERAL public.portal_pace_pricing($1,$2,w.withdrawn_at) q
 WHERE p.order_id=$1 AND (r.change_id=$3 OR w.withdrawn_at>=$5)`,
			o.ID, period, pendingPace, invoice.AmountPaid, withdrawn).Scan(&undone, &without); err != nil {
			return errTriageStorage
		}
		if pendingPace != "" && !undone {
			return errors.New("card billing: the accepted Pace change is awaiting provider confirmation")
		}
		if without {
			expected = invoice.AmountPaid
		}
	}
	return settleCardCharge(ctx, tx, o.VAT, o.ID, period, invoice.ID, invoice.AmountPaid, expected, invoice.Currency)
}

// checkoutLines are a Checkout's lines: the order's own price, then one line
// per add-on, adding up to total.
func checkoutLines(name string, total int64, addons []orderAddon, lang string, monthly bool) []stripe.Line {
	var lines []stripe.Line
	for _, a := range addons {
		total -= a.TotalMinor()
		lines = append(lines, stripe.Line{Name: addonLine(a, lang), AmountMinor: a.TotalMinor(), Monthly: monthly, Addon: a.ID})
	}
	if total > 0 {
		lines = append([]stripe.Line{{Name: name, AmountMinor: total, Monthly: monthly}}, lines...)
	}
	return lines
}

// removeEndedAddons removes, from a newly completed subscription, the items of
// add-ons the client ended while its Checkout was still open: that session
// was created with them.
func (s *Foundation) removeEndedAddons(ctx context.Context, tx pgx.Tx, subscription string) error {
	var order string
	err := tx.QueryRow(ctx, `SELECT order_id FROM portal_card_checkouts WHERE subscription_id=$1`, subscription).Scan(&order)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return errTriageStorage
	}
	addons, err := readOrderAddons(ctx, tx, order)
	if err != nil {
		return err
	}
	for _, a := range addons {
		if a.Monthly() && a.LastMonth != nil && a.Removed == nil {
			cfg := s.cardBilling()
			if cfg == nil || cfg.Stripe.RemoveSubscriptionAddon(ctx, subscription, a.ID) != nil {
				return errors.New("card billing: an ended add-on was not removed from the new subscription")
			}
			if _, err = tx.Exec(ctx, `INSERT INTO portal_addon_removals(order_id,addon_id) VALUES($1,$2) ON CONFLICT DO NOTHING`, order, a.ID); err != nil {
				return errTriageStorage
			}
		}
	}
	return nil
}

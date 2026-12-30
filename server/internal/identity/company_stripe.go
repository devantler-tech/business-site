package identity

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/stripe"
	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

const companyStripeWebhookPath = "/portal/stripe/company-test-webhook"

// CompanyStripeCheckout supplies credentials only for the company sandbox.
type CompanyStripeCheckout struct {
	Client        *stripe.Client
	SigningSecret string
	TaxRate       string
	Now           func() time.Time
}

// EnableCompanyStripeCheckout registers the separate Test mode credentials for company orders.
func (s *Foundation) EnableCompanyStripeCheckout(cfg CompanyStripeCheckout) error {
	if !cfg.Client.IsSandbox() || !strings.HasPrefix(cfg.SigningSecret, "whsec_") ||
		len(cfg.SigningSecret) <= len("whsec_") || !strings.HasPrefix(cfg.TaxRate, "txr_") || cfg.Now == nil {
		return errors.New("company Stripe sandbox is invalid")
	}
	if live := s.cards.Load(); live != nil && live.WebhookSecret == cfg.SigningSecret {
		return errors.New("company Stripe sandbox needs a separate webhook secret")
	}
	s.companyStripe.Store(&cfg)
	return nil
}

func (s *Foundation) companyStripeEnabled(ctx context.Context) bool {
	if !s.ready(ctx) {
		return false
	}
	enabled, err := s.flags.BooleanValue(ctx, "portal-company-stripe-test", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled && s.ready(ctx)
}

// RequireCompanyStripeCheckout is set at production startup. It keeps company
// project access independent of ordering and prevents fallback to internal credit.
func (s *Foundation) RequireCompanyStripeCheckout() {
	s.companyStripeRequired = true
}

func (s *Foundation) companyOrderIntakeReady(ctx context.Context) bool {
	if !s.internalOrderingReady(ctx) || !s.orderIntakeReady(ctx) {
		return false
	}
	enabled := s.companyStripeEnabled(ctx)
	if s.companyStripeRequired || enabled {
		return s.companyStripe.Load() != nil && enabled
	}
	return true
}

const companyCheckoutLock = 1869820535

func lockCompanyCheckouts(ctx context.Context, tx pgx.Tx, order string) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1, hashtext($2))`, companyCheckoutLock, order); err != nil {
		return errTriageStorage
	}
	return nil
}

// ensureCompanyStripeCheckouts only receives an order returned by an authorized
// company customer request. The immutable order also binds it to the sandbox.
func (s *Foundation) ensureCompanyStripeCheckouts(ctx context.Context, order, portal, lang string) error {
	cfg := s.companyStripe.Load()
	if cfg == nil || !s.companyStripeEnabled(ctx) {
		return ErrDenied
	}
	var intents []companyCheckoutIntent
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// The web role does not edit orders. Serialize creation of the sandbox
		// sessions without taking a write lock on the immutable order.
		if err := lockCompanyCheckouts(ctx, tx, order); err != nil {
			return err
		}
		var request string
		var o projectOrder
		var withdrawn, ended bool
		err := tx.QueryRow(ctx, `SELECT request_id,one_time_minor,monthly_minor,monthly_from,
 EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=o.id),
 EXISTS (SELECT 1 FROM portal_order_ends e WHERE e.order_id=o.id)
 FROM portal_orders o WHERE id=$1 AND internal_funding_workspace=$2 AND company_test_checkout`,
			order, operatorWorkspace).Scan(&request, &o.OneTimeMinor, &o.MonthlyMinor, &o.MonthlyFrom, &withdrawn, &ended)
		if errors.Is(err, pgx.ErrNoRows) || withdrawn {
			return ErrDenied
		}
		if err != nil {
			return errTriageStorage
		}
		if ended {
			o.MonthlyMinor = 0
		}
		addons, err := readOrderAddons(ctx, tx, order)
		if err != nil {
			return err
		}
		back := portal + "/requests/" + request + "?lang=" + lang
		for _, purpose := range cardPurposes(o.OneTimeMinor, o.MonthlyMinor) {
			latest, attempt, err := readLatestCompanyCheckout(ctx, tx, order, purpose, cfg.Now())
			if err != nil {
				return err
			}
			if !latest.Replaceable() {
				continue
			}
			var existing companyCheckoutIntent
			err = existing.scan(tx.QueryRow(ctx, `SELECT `+companyCheckoutIntentColumns+`
 FROM portal_company_stripe_checkout_intents i WHERE i.order_id=$1 AND i.purpose=$2 AND i.attempt=$3`, order, purpose, attempt+1))
			if err == nil {
				intents = append(intents, existing)
				continue
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return errTriageStorage
			}
			if cfg.Client.CheckSandboxTaxRate(ctx, cfg.TaxRate) != nil || !s.companyStripeEnabled(ctx) {
				return ErrDenied
			}
			expected := o.OneTimeMinor
			key := "portal-company-" + secret()
			selection := stripe.Checkout{
				Mode: "payment", TaxRate: cfg.TaxRate, ClientReference: order, Locale: lang, SuccessURL: back, CancelURL: back,
				Metadata:        map[string]string{"portal_company_order": order},
				SessionMetadata: map[string]string{companyCheckoutAttemptMetadata: key},
				Lines:           checkoutLines("Devantler Tech", expected, periodAddons(addons, "acceptance"), lang, false),
			}
			if purpose == "monthly" {
				expected = periodMonthly(o.MonthlyMinor, addons, "monthly")
				selection.Mode = "subscription"
				selection.BillingCycleAnchor = firstAnchor(o.MonthlyFrom, cfg.Now())
				selection.Lines = checkoutLines("Devantler Tech", expected, periodAddons(addons, "monthly"), lang, true)
			}
			if _, err = tx.Exec(ctx, `INSERT INTO portal_company_stripe_checkout_intents
 (order_id,purpose,attempt,stripe_key,selection,expected_minor) VALUES($1,$2,$3,$4,$5,$6)`, order, purpose, attempt+1, key, selection, expected); err != nil {
				return errTriageStorage
			}
			intents = append(intents, companyCheckoutIntent{Purpose: purpose, Attempt: attempt + 1})
		}
		if !s.companyStripeEnabled(ctx) {
			return ErrDenied
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, intent := range intents {
		// Each provider call has a committed intent and saves its own result.
		// A failed subscription cannot roll back a recorded one-time Checkout.
		if err := s.finishCompanyCheckout(ctx, cfg, order, intent.Purpose, intent.Attempt, false); err != nil {
			return err
		}
	}
	return nil
}

func readLatestCompanyCheckout(ctx context.Context, db queryRower, order, purpose string, now time.Time) (orderCheckout, int, error) {
	checkout := orderCheckout{Purpose: purpose, State: "closed"}
	var attempt int
	// An elapsed link should disappear, but only Stripe can confirm that
	// this session is safe to replace. A completed payment may arrive late.
	err := db.QueryRow(ctx, `SELECT attempt,COALESCE(checkout_url,''),
 CASE WHEN state='open' AND expires_at<=$3 THEN 'processing' ELSE state END
 FROM portal_company_stripe_checkouts WHERE order_id=$1 AND purpose=$2 ORDER BY (state='paid') DESC,attempt DESC LIMIT 1`, order, purpose, now).
		Scan(&attempt, &checkout.URL, &checkout.State)
	if errors.Is(err, pgx.ErrNoRows) {
		return checkout, 0, nil
	}
	return checkout, attempt, err
}

func (b *browser) companyStripeWebhook(w http.ResponseWriter, r *http.Request) {
	cfg := b.foundation.companyStripe.Load()
	if r.Method != http.MethodPost || cfg == nil || !b.foundation.companyStripeEnabled(r.Context()) {
		http.NotFound(w, r)
		return
	}
	const limit = 256 << 10
	payload, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil || len(payload) > limit {
		http.Error(w, "Invalid test event", http.StatusBadRequest)
		return
	}
	event, err := stripe.VerifySandboxEvent(payload, r.Header.Get("Stripe-Signature"), cfg.SigningSecret, cfg.Now())
	if err != nil {
		http.Error(w, "Invalid test event", http.StatusBadRequest)
		return
	}
	if err := b.foundation.recordCompanyStripeEvent(r.Context(), event, cfg.Now()); err != nil {
		log.Print("portal: a company test payment event was not recorded")
		http.Error(w, "Test event not processed", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Foundation) recordCompanyStripeEvent(ctx context.Context, event stripe.Event, now time.Time) error {
	switch event.Type {
	case "invoice.paid":
		return s.recordCompanyStripeInvoice(ctx, event.Data.Object, now)
	case "checkout.session.completed", "checkout.session.async_payment_succeeded", "checkout.session.expired", "checkout.session.async_payment_failed":
	default:
		return nil
	}
	var session stripe.Session
	if err := json.Unmarshal(event.Data.Object, &session); err != nil {
		return errTriageStorage
	}
	var subscriptionOrder string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		recoverable := session.Metadata[companyCheckoutAttemptMetadata] != "" && opaqueRequestID.MatchString(session.ClientReferenceID)
		if recoverable {
			if err := lockCompanyCheckouts(ctx, tx, session.ClientReferenceID); err != nil {
				return err
			}
		}
		var order, purpose, state string
		var expected int64
		err := tx.QueryRow(ctx, `SELECT c.order_id,c.purpose,c.state,i.expected_minor FROM portal_company_stripe_checkouts c
 JOIN portal_company_stripe_checkout_intents i USING (order_id,purpose,attempt)
 WHERE c.session_id=$1 FOR UPDATE OF c`, session.ID).Scan(&order, &purpose, &state, &expected)
		if errors.Is(err, pgx.ErrNoRows) && recoverable {
			var intent companyCheckoutIntent
			intent, err = recoverCompanyCheckoutEvent(ctx, tx, session)
			order, purpose, state, expected = session.ClientReferenceID, intent.Purpose, "open", intent.Expected
		}
		if errors.Is(err, pgx.ErrNoRows) {
			// A dedicated sandbox can also contain Dashboard test sessions.
			return nil
		}
		if err != nil || order != session.ClientReferenceID || session.Currency != "dkk" ||
			(purpose == "one-time" && (session.Mode != "payment" || session.AmountTotal != expected)) ||
			(purpose == "monthly" && session.Mode != "subscription") {
			return errTriageStorage
		}
		if purpose == "monthly" && event.Type == "checkout.session.completed" {
			if session.Subscription == "" {
				return errTriageStorage
			}
			subscriptionOrder = order
		}
		if state == "paid" {
			return nil
		}
		if !s.companyStripeEnabled(ctx) {
			return ErrDenied
		}
		switch {
		case event.Type == "checkout.session.expired" || event.Type == "checkout.session.async_payment_failed":
			_, err = tx.Exec(ctx, `UPDATE portal_company_stripe_checkouts SET state='closed' WHERE session_id=$1`, session.ID)
		case purpose == "one-time" && session.PaymentStatus == "paid":
			_, err = tx.Exec(ctx, `UPDATE portal_company_stripe_checkouts SET state='paid',paid_at=$2 WHERE session_id=$1`, session.ID, now)
		case state == "open":
			_, err = tx.Exec(ctx, `UPDATE portal_company_stripe_checkouts
 SET state='processing',subscription_id=NULLIF($2,'') WHERE session_id=$1`, session.ID, session.Subscription)
		}
		return err
	})
	if err != nil || subscriptionOrder == "" {
		return err
	}
	if err := s.endCompanyCheckouts(ctx, subscriptionOrder); err != nil {
		return err
	}
	return s.removeCompanySubscriptionAddons(ctx, subscriptionOrder)
}

func (s *Foundation) recordCompanyStripeInvoice(ctx context.Context, payload json.RawMessage, now time.Time) error {
	var invoice stripe.Invoice
	if err := json.Unmarshal(payload, &invoice); err != nil {
		return errTriageStorage
	}
	subscription := invoice.SubscriptionID()
	if subscription == "" || invoice.BillingReason != "subscription_cycle" ||
		invoice.Status != "paid" || invoice.AmountPaid <= 0 || invoice.Created <= 0 {
		return nil
	}
	issued := time.Unix(invoice.Created, 0)
	month := billingMonth("card", issued)
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var session, order, state string
		var monthly int64
		var allowed bool
		err := tx.QueryRow(ctx, `SELECT c.session_id,c.order_id,c.state,o.monthly_minor,
 o.monthly_from<=$2 AND NOT EXISTS (SELECT 1 FROM `+effectiveOrderEnds+` e WHERE e.order_id=o.id AND e.last_month<$2)
 AND NOT EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=o.id)
 FROM portal_company_stripe_checkouts c JOIN portal_orders o ON o.id=c.order_id
 WHERE c.purpose='monthly' AND c.subscription_id=$1 FOR UPDATE OF c`, subscription, month).Scan(&session, &order, &state, &monthly, &allowed)
		reference := invoice.Parent.SubscriptionDetails.Metadata["portal_company_order"]
		if errors.Is(err, pgx.ErrNoRows) {
			// Stripe can deliver the first invoice before the session event.
			// Retry a known company Checkout until its subscription is bound.
			if reference != "" {
				var pending bool
				err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM portal_company_stripe_checkouts
 WHERE order_id=$1 AND purpose='monthly' AND state IN ('open','processing')) OR EXISTS (
 SELECT 1 FROM portal_company_stripe_checkout_intents i WHERE i.order_id=$1 AND i.purpose='monthly'
 AND NOT EXISTS (SELECT 1 FROM portal_company_stripe_checkouts c WHERE c.order_id=i.order_id AND c.purpose=i.purpose AND c.attempt=i.attempt))`, reference).Scan(&pending)
				if err != nil || pending {
					return errTriageStorage
				}
			}
			return nil
		}
		if err != nil {
			return errTriageStorage
		}
		if state == "closed" || !allowed || invoice.Currency != "dkk" || reference != order || month.After(billingMonth("card", now)) {
			return nil
		}
		pricing := projectOrder{MonthlyMinor: monthly}
		pricing.Addons, err = readOrderAddons(ctx, tx, order)
		if err != nil {
			return err
		}
		changes, err := readPaceChanges(ctx, tx, order)
		if err != nil {
			return err
		}
		for _, change := range changes {
			if change.Accepted.After(issued) || change.Withdrawn != nil && !change.Withdrawn.After(issued) ||
				change.NoticeRequired && change.EarlyStart == nil && (change.NoticeReceived == nil || change.NoticeReceived.After(issued)) {
				continue
			}
			change.Withdrawn = nil
			pricing.PaceChanges = append(pricing.PaceChanges, change)
		}
		if expected, _ := pricing.monthlyPricing(monthPeriod(month)); invoice.AmountPaid != expected {
			return nil
		}
		if !s.companyStripeEnabled(ctx) {
			return errTriageStorage
		}
		if _, err := tx.Exec(ctx, `INSERT INTO portal_company_stripe_invoices(invoice_id,session_id,billing_month,amount_minor,paid_at)
 VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, invoice.ID, session, month, invoice.AmountPaid, now); err != nil {
			return errTriageStorage
		}
		_, err = tx.Exec(ctx, `UPDATE portal_company_stripe_checkouts SET state='paid',paid_at=$2 WHERE session_id=$1 AND state<>'paid'`, session, now)
		return err
	})
}

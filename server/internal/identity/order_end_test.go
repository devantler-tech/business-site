package identity

import (
	"context"
	"html"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

const orderEndPath = "/portal/operator/requests/" + proposalRequestID + "/order-end"

// The older request reaches Stripe only after the customer has withdrawn.
type delayedCardEnd struct {
	StripeAPI
	before func()
}

func (d *delayedCardEnd) CancelSubscriptionAt(ctx context.Context, subscription string, at time.Time) (time.Time, error) {
	if f := d.before; f != nil {
		d.before = nil
		f()
	}
	return d.StripeAPI.CancelSubscriptionAt(ctx, subscription, at)
}

func TestCardWithdrawalWinsDuringAnOrderEnd(t *testing.T) {
	b, fake := subscribedCardOrder(t)
	_, _, first := withdrawal(t, b)
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_order_ends
 (order_id,last_month,source,operator_issuer,operator_subject)
 SELECT id,monthly_from+interval '2 months','operator','https://fixture.invalid','owner' FROM portal_orders`)
	cfg := *b.svc.cardBilling()
	cfg.Stripe = &delayedCardEnd{cfg.Stripe, func() { withdraw(t, b) }}
	b.svc.cards.Store(&cfg)
	if err := b.svc.scheduleCardEnd(t.Context(), orderID(t, b)); err != nil {
		t.Fatal(err)
	}
	calls := stripeCancels(fake)
	if len(calls) == 0 || calls[len(calls)-1].Get("cancel_at") != strconv.FormatInt(first.Unix(), 10) {
		t.Fatalf("the later end won at Stripe: %v", calls)
	}
	var confirmed time.Time
	if err := b.pool.QueryRow(t.Context(), `SELECT cancel_at FROM portal_withdrawal_cancellations WHERE subscription_id='sub_1'`).Scan(&confirmed); err != nil || !confirmed.Equal(first) {
		t.Fatal("the withdrawal end was not confirmed", err)
	}
}

func TestCardEndFindsCheckoutCommittedWhileLocked(t *testing.T) {
	b, fake := cardOrderFixture(t, 0, 12500)
	placeCardOrder(t, b)
	last := billingMonth("card", b.svc.cardBilling().Now())
	form := clientEndForm(t, b, "en", monthPeriod(last))
	// Pause after the committed end found no subscription, before it releases
	// the scheduling lock. The webhook must finish while that lock is held.
	pause := installCompletedRead(t, b, "SELECT c.subscription_id,e.last_month")
	resume := onceRelease(pause.release)
	defer resume()
	done := make(chan int, 1)
	go func() {
		status, _, _ := b.request("POST", clientEndPath, form, b.site.URL)
		done <- status
	}()
	select {
	case <-pause.blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("the customer end did not check for a subscription")
	}
	mustSend(t, b, "evt_late_checkout", "checkout.session.completed", map[string]any{
		"id": "cs_test_1", "mode": "subscription", "payment_status": "no_payment_required",
		"amount_total": 0, "currency": "dkk", "subscription": "sub_late",
	})
	if len(stripeCancels(fake)) != 0 {
		t.Fatal("the webhook scheduled an end while the lock was held")
	}
	resume()
	if status := <-done; status != 303 {
		t.Fatalf("customer end returned %d", status)
	}
	var at time.Time
	if err := b.pool.QueryRow(t.Context(), `SELECT cancel_at FROM portal_card_cancellations WHERE subscription_id='sub_late'`).Scan(&at); err != nil ||
		!at.Equal(last.AddDate(0, 1, 0)) || len(stripeCancels(fake)) != 1 {
		t.Fatalf("the lock holder missed the new subscription: %v, %v", at, err)
	}
}

func TestCardEndReturnsOnStripeRefusal(t *testing.T) {
	b, fake := subscribedCardOrder(t)
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_order_ends(order_id,last_month,source,client_issuer,client_subject)
 SELECT id,monthly_from,'client',client_issuer,client_subject FROM portal_orders`)
	fake.mu.Lock()
	fake.failCancel = true
	fake.mu.Unlock()
	err := b.svc.scheduleCardEnd(t.Context(), orderID(t, b))
	if err == nil || len(stripeCancels(fake)) != 1 {
		t.Fatalf("expected one refused cancellation and an error, got %v", err)
	}
}

func TestPrivateCardEarlierEndDuringOperatorCall(t *testing.T) {
	for _, response := range []string{"confirmed", "failed"} {
		t.Run(response, func(t *testing.T) {
			b, fake := subscribedCardOrder(t)
			last := billingMonth("card", time.Now())
			fixtureExec(t, migrationDB(t), `INSERT INTO portal_order_ends
 (order_id,last_month,source,operator_issuer,operator_subject)
 SELECT id,$1,'operator','https://fixture.invalid','owner' FROM portal_orders`, last.AddDate(0, 3, 0))
			cfg := *b.svc.cardBilling()
			cfg.Stripe = &delayedCardEnd{cfg.Stripe, func() {
				confirmEarlierCardEnd(t, b, last)
				fake.mu.Lock()
				fake.failCancel = response == "failed"
				fake.mu.Unlock()
			}}
			if err := b.svc.EnableCardBilling(cfg); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := b.svc.scheduleCardEnd(t.Context(), orderID(t, b)); err != nil {
					t.Fatal(err)
				}
				calls := stripeCancels(fake)
				if len(calls) != 2 || calls[1].Get("cancel_at") != strconv.FormatInt(last.AddDate(0, 1, 0).Unix(), 10) {
					t.Fatalf("the customer's date must win on the first pass and stay on retry: %v", calls)
				}
			}
			// A withdrawal before the first payment can use this same confirmation.
			withdraw(t, b)
			var reused bool
			if err := b.pool.QueryRow(t.Context(), `SELECT x.cancel_at=w.cancel_at FROM portal_earlier_card_cancellations x
 JOIN portal_withdrawal_cancellations w USING(subscription_id) WHERE x.subscription_id='sub_1'`).Scan(&reused); err != nil || !reused || len(stripeCancels(fake)) != 2 {
				t.Fatalf("withdrawal missed the earlier confirmed end: %v", err)
			}
		})
	}
}

func confirmEarlierCardEnd(t *testing.T, b *browserFixture, last time.Time) {
	t.Helper()
	form := clientEndForm(t, b, "en", monthPeriod(last))
	if status, _, h := b.request("POST", clientEndPath, form, b.site.URL); status != 303 || strings.Contains(h.Get("Location"), "changed") {
		t.Fatalf("earlier customer end returned %d, %s", status, h.Get("Location"))
	}
}

func TestPrivateCardEarlierEndNeedsItsOwnConfirmation(t *testing.T) {
	for _, resolution := range []string{"operator retry", "card worker", "Stripe Dashboard"} {
		t.Run(resolution, func(t *testing.T) {
			b, fake := subscribedCardOrder(t)
			last := billingMonth("card", time.Now())
			renewal := last.AddDate(0, 1, 0)
			later := last.AddDate(0, 3, 0)
			client := b.client
			form, _ := operatorEndForm(t, b, "future-end-operator")
			if status, _, _ := b.request("POST", orderEndPath, endForm(form, later), b.site.URL); status != 303 {
				t.Fatalf("operator end returned %d", status)
			}
			operator := b.client
			b.client = client
			fake.mu.Lock()
			fake.failCancel = true
			fake.mu.Unlock()
			confirmEarlierCardEnd(t, b, last)
			b.client = operator
			page := "/portal/operator/requests/" + proposalRequestID + "?lang=en"
			body := mustPage(t, b, page)
			if !strings.Contains(body, "Ask Stripe again") || !strings.Contains(operatorInbox(t, b, "en"), "Stripe has not confirmed that the monthly payment ends after "+monthPeriod(last)) {
				t.Fatal("the old Stripe confirmation hid the failed earlier cancellation")
			}
			if resolution == "operator retry" {
				retry := workNativeForm(t, body, "operator/requests/"+proposalRequestID+"/order-end")
				if status, _, _ := b.request("POST", orderEndPath, retry, b.site.URL); status != 303 {
					t.Fatalf("earlier end retry returned %d", status)
				}
			}
			if resolution == "card worker" {
				if err := b.svc.retryCardEnds(t.Context(), 10*time.Second); err != nil {
					t.Fatal(err)
				}
			}
			if resolution != "Stripe Dashboard" {
				if !strings.Contains(mustPage(t, b, page), "Stripe ends the subscription on "+renewal.Format(time.DateOnly)) {
					t.Fatal("the retry did not confirm the customer's earlier end")
				}
			}
			mustSend(t, b, "evt_stop", "customer.subscription.deleted", map[string]any{"id": "sub_1", "ended_at": renewal.Unix()})
			if strings.Contains(operatorInbox(t, b, "en"), "payment-attention") || strings.Contains(mustPage(t, b, page), "Ask Stripe again") {
				t.Fatal("the operator is still asked to cancel a subscription that has ended")
			}
			var correct bool
			if err := b.pool.QueryRow(t.Context(), `SELECT c.cancel_at=$1 AND x.cancel_at=$2
 AND NOT EXISTS (SELECT 1 FROM portal_mail_outbox WHERE kind='card-stopped')
 FROM portal_card_cancellations c JOIN portal_earlier_card_cancellations x USING(subscription_id)
 WHERE c.subscription_id='sub_1'`, later.AddDate(0, 1, 0), renewal).Scan(&correct); err != nil || !correct {
				t.Fatalf("expected both original and revised dates, without an unexpected-stop email: %v", err)
			}
		})
	}
}

// operatorEndForm signs in an operator and reads the request page's own end
// form: its CSRF token and order.
func operatorEndForm(t *testing.T, b *browserFixture, subject string) (url.Values, string) {
	t.Helper()
	_, body, f := operatorOrderForm(t, b, subject)
	if !strings.Contains(body, "end=choose") || strings.Contains(body, `action="`+orderEndPath+`"`) {
		t.Fatal("operator page offers no end form")
	}
	return f, body
}

// endForm returns the form with a last billed month.
func endForm(f url.Values, month time.Time) url.Values {
	g := url.Values{}
	for k, v := range f {
		g[k] = v
	}
	g.Set("last_month", month.Format("2006-01"))
	g.Set("confirmation", month.Format("2006-01"))
	return g
}

// bookedDanishOrder places a Danish invoice order and books its acceptance
// invoice, with the client still signed in.
func bookedDanishOrder(t *testing.T) (*browserFixture, *fakeNumina, InvoiceBilling) {
	t.Helper()
	b, fake, cfg := danishOrderFixture(t)
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil || chargeStates(t, b)["acceptance"] != "booked" {
		t.Fatal("acceptance invoice not booked", err)
	}
	return b, fake, cfg
}

// subscribedCardOrder places a card order with a one-time and a monthly
// amount whose subscription sub_1 has completed, with the client signed in.
func subscribedCardOrder(t *testing.T) (*browserFixture, *fakeStripe) {
	t.Helper()
	return subscribedCardOrderWith(t, 375000)
}

// subscribedCardOrderWith is subscribedCardOrder with the order's one-time
// amount, zero for none. The monthly Checkout follows the one-time one.
func subscribedCardOrderWith(t *testing.T, oneTime int64) (*browserFixture, *fakeStripe) {
	t.Helper()
	b, fake := cardOrderFixture(t, oneTime, 12500)
	placeCardOrder(t, b)
	session := "cs_test_1"
	if oneTime > 0 {
		session = "cs_test_2"
	}
	if sendEvent(t, b, "evt_sub", "checkout.session.completed", map[string]any{"id": session, "mode": "subscription", "payment_status": "no_payment_required", "amount_total": 0, "currency": "dkk", "subscription": "sub_1"}, webhookSecret) != 200 {
		t.Fatal("subscription completion refused")
	}
	return b, fake
}

// TestInvoiceBillingStopsAfterTheLastBilledMonth ends an invoice order's
// monthly billing in the month it was placed: no monthly invoice follows.
func TestInvoiceBillingStopsAfterTheLastBilledMonth(t *testing.T) {
	b, fake, cfg := bookedDanishOrder(t)
	f, _ := operatorEndForm(t, b, "end-operator")
	now := currentMonth(time.Now())
	if status, _, _ := b.request("POST", orderEndPath, endForm(f, now.AddDate(0, -1, 0)), b.site.URL); status != 409 {
		t.Fatalf("a new end in a past month admitted: %d", status)
	}
	for name, bad := range map[string]url.Values{
		"distant month":  endForm(f, now.AddDate(11, 0, 0)),
		"no month":       f,
		"extra field":    func() url.Values { g := endForm(f, now); g.Set("amount", "1"); return g }(),
		"repeated month": func() url.Values { g := endForm(f, now); g.Add("last_month", now.Format("2006-01")); return g }(),
	} {
		if status, _, _ := b.request("POST", orderEndPath, bad, b.site.URL); status != 400 {
			t.Fatalf("%s admitted: %d", name, status)
		}
	}
	other := endForm(f, now)
	other.Set("order", strings.Repeat("A", 26))
	if status, _, _ := b.request("POST", orderEndPath, other, b.site.URL); status != 409 {
		t.Fatalf("another order's end admitted: %d", status)
	}
	for range 2 {
		if status, _, h := b.request("POST", orderEndPath, endForm(f, now), b.site.URL); status != 303 || !strings.HasSuffix(h.Get("Location"), "?lang=en") {
			t.Fatalf("end or retry refused: %d", status)
		}
	}
	if status, _, _ := b.request("POST", orderEndPath, endForm(f, now.AddDate(0, 1, 0)), b.site.URL); status != 409 {
		t.Fatalf("a second, different end admitted: %d", status)
	}
	month := syncNextMonth(t, b, cfg)
	if states := chargeStates(t, b); len(states) != 1 || fake.count() != 1 {
		t.Fatalf("billing continued after the last month (%s): %v", month, states)
	}
	_, body, _ := b.request("GET", "/portal/operator/requests/"+proposalRequestID+"?lang=da", nil, "")
	if !strings.Contains(body, "Månedlig betaling slutter efter "+now.Format("2006-01")) || strings.Contains(body, "Afslut månedlig betaling") {
		t.Fatal("operator page does not show the end")
	}
	billingFlags(t, b, false)
	if status, _, _ := b.request("POST", orderEndPath, endForm(f, now), b.site.URL); status != 403 {
		t.Fatalf("closed gate admitted an end: %d", status)
	}
}

// TestPrivateCardEndsMonthlyBillingAtTheNextRenewal ends a card order: Stripe
// is asked to end the subscription when it would next renew, a failed request
// can be repeated, and a renewal after the end never funds a month.
func TestPrivateCardEndsMonthlyBillingAtTheNextRenewal(t *testing.T) {
	b, fake := subscribedCardOrder(t)
	order := orderID(t, b)
	f, _ := operatorEndForm(t, b, "card-end-operator")
	now := currentMonth(time.Now())
	assertMachineCannotEndOrder(t, b, fake, order, endForm(f, now))
	fake.mu.Lock()
	fake.failCancel = true
	fake.mu.Unlock()
	if status, _, _ := b.request("POST", orderEndPath, endForm(f, now), b.site.URL); status != 303 {
		t.Fatalf("card end refused: %d", status)
	}
	_, body, _ := b.request("GET", "/portal/operator/requests/"+proposalRequestID+"?lang=en", nil, "")
	if !strings.Contains(body, "Stripe has not confirmed the subscription") || !strings.Contains(body, "Ask Stripe again") {
		t.Fatal("an unconfirmed Stripe end is not offered again")
	}
	if status, _, _ := b.request("POST", orderEndPath, endForm(f, now), b.site.URL); status != 303 {
		t.Fatalf("retry refused: %d", status)
	}
	fake.mu.Lock()
	cancels := append([]url.Values(nil), fake.cancels...)
	fake.mu.Unlock()
	renewal := now.AddDate(0, 1, 0)
	last := cancels[len(cancels)-1]
	if len(cancels) != 2 || last.Get("subscription") != "sub_1" || last.Get("cancel_at") != strconv.FormatInt(renewal.Unix(), 10) || last.Get("proration_behavior") != "none" {
		t.Fatalf("subscription end request differs: %v", cancels)
	}
	_, body, _ = b.request("GET", "/portal/operator/requests/"+proposalRequestID+"?lang=en", nil, "")
	if !strings.Contains(body, "Stripe ends the subscription on "+renewal.Format("2006-01-02")) || strings.Contains(body, "Ask Stripe again") {
		t.Fatal("the confirmed end is not shown")
	}
	renewed := map[string]any{"id": "in_after", "billing_reason": "subscription_cycle", "amount_paid": 12500, "currency": "dkk", "created": renewal.Add(time.Hour).Unix(), "parent": map[string]any{"subscription_details": map[string]any{"subscription": "sub_1", "metadata": map[string]string{"portal_order": order}}}}
	if sendEvent(t, b, "evt_after", "invoice.paid", renewed, webhookSecret) != 200 || len(chargeStates(t, b)) != 0 {
		t.Fatal("a renewal after the last billed month funded a month")
	}
	if sendEvent(t, b, "evt_deleted", "customer.subscription.deleted", map[string]any{"id": "sub_1", "ended_at": renewal.Unix()}, webhookSecret) != 200 {
		t.Fatal("subscription end refused")
	}
	var source string
	if err := b.pool.QueryRow(b.f.ctx, `SELECT source FROM portal_order_ends WHERE order_id=$1`, order).Scan(&source); err != nil || source != "operator" {
		t.Fatal("Stripe's end replaced the operator's", source, err)
	}
	// The renewal at midnight belongs to the month before; the page names the moment itself.
	_, body, _ = b.request("GET", "/portal/operator/requests/"+proposalRequestID+"?lang=en", nil, "")
	if !strings.Contains(html.UnescapeString(body), "Monthly billing ends after "+now.Format("2006-01")+" · Stripe ended the subscription on "+danishTime(renewal, "en")) || strings.Contains(body, "Stripe ends the subscription on") {
		t.Fatal("the operator page does not show when the subscription ended")
	}
}

func assertMachineCannotEndOrder(t *testing.T, b *browserFixture, fake *fakeStripe, order string, form url.Values) {
	t.Helper()
	subject := linkFixtureAgent(t, b, []string{agentPortalView})
	token := fixtureAgentToken(t, b, subject)
	machine := agentClient(b)
	if status, _, _ := agentRequest(t, b, machine, http.MethodGet, operatorAPIRoot+"/openapi.json", token); status != http.StatusOK {
		t.Fatalf("the agent's permitted read returned %d", status)
	}

	for _, caller := range []struct {
		client *http.Client
		want   int
	}{
		{machine, http.StatusForbidden},
		{b.client, http.StatusUnauthorized},
	} {
		request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, b.site.URL+orderEndPath, strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		request.Header.Set("Origin", b.site.URL)
		response, err := caller.client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		if err := response.Body.Close(); err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != caller.want {
			t.Errorf("agent's agreement end returned %d, want %d", response.StatusCode, caller.want)
		}
	}

	var ended bool
	if err := b.pool.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM portal_order_ends WHERE order_id=$1)`, order).Scan(&ended); err != nil {
		t.Fatal(err)
	}
	if ended || len(stripeCancels(fake)) != 0 {
		t.Fatal("an agent ended the agreement in the portal or at the payment provider")
	}
}

// TestPrivateCardShowsWhenStripeStoppedEarly keeps the agreed last month and the planned
// end, and shows the operator when the subscription really stopped (#1812).
func TestPrivateCardShowsWhenStripeStoppedEarly(t *testing.T) {
	b, _ := subscribedCardOrder(t)
	f, _ := operatorEndForm(t, b, "early-stop-operator")
	last := currentMonth(time.Now()).AddDate(0, 2, 0)
	if status, _, _ := b.request("POST", orderEndPath, endForm(f, last), b.site.URL); status != 303 {
		t.Fatalf("card end refused: %d", status)
	}
	stopped := last.AddDate(0, 0, 9).Add(12 * time.Hour)
	mustSend(t, b, "evt_gone", "customer.subscription.deleted", map[string]any{"id": "sub_1", "ended_at": stopped.Unix()})
	mustSend(t, b, "evt_gone_again", "customer.subscription.deleted", map[string]any{"id": "sub_1", "ended_at": stopped.Add(time.Hour).Unix()})
	for lang, want := range map[string][2]string{
		"en": {"Stripe ended the subscription on ", "Stripe ends the subscription"},
		"da": {"Stripe afsluttede abonnementet den ", "Stripe afslutter abonnementet"},
	} {
		_, body, _ := b.request("GET", "/portal/operator/requests/"+proposalRequestID+"?lang="+lang, nil, "")
		if !strings.Contains(html.UnescapeString(body), last.Format("2006-01")+" · "+want[0]+danishTime(stopped, lang)) || strings.Contains(body, want[1]) {
			t.Errorf("%s: the operator page does not show when the subscription ended", lang)
		}
	}
	var month, planned time.Time
	if err := b.pool.QueryRow(b.f.ctx, `SELECT e.last_month,c.cancel_at FROM portal_order_ends e JOIN portal_card_cancellations c USING(order_id)`).Scan(&month, &planned); err != nil || !month.Equal(last) || !planned.Equal(last.AddDate(0, 1, 0)) {
		t.Errorf("the agreed month or the planned end changed: %s %s %v", month, planned, err)
	}
}

// TestPrivateCardRefundsAndDisputesStopFunding reverses a funded one-time
// payment and a funded month through Stripe's own PaymentIntent references.
func TestPrivateCardRefundsAndDisputesStopFunding(t *testing.T) {
	b, fake := cardOrderFixture(t, 375000, 12500)
	placeCardOrder(t, b)
	order := orderID(t, b)
	fake.mu.Lock()
	fake.intents["pi_one"], fake.intents["pi_month"] = "cs_test_1", "in_1"
	fake.mu.Unlock()
	if sendEvent(t, b, "evt_early_refund", "charge.refunded", map[string]any{"id": "ch_1", "payment_intent": "pi_one", "amount_refunded": 375000}, webhookSecret) != 500 {
		t.Fatal("a refund of the portal's own unfunded payment was not deferred")
	}
	if sendEvent(t, b, "evt_one", "checkout.session.completed", map[string]any{"id": "cs_test_1", "mode": "payment", "payment_status": "paid", "amount_total": 375000, "currency": "dkk"}, webhookSecret) != 200 {
		t.Fatal("one-time payment refused")
	}
	anchor := firstAnchor(firstOfNextMonth(time.Now()), time.Now())
	monthly := map[string]any{"id": "in_1", "billing_reason": "subscription_cycle", "amount_paid": 12500, "currency": "dkk", "created": anchor.Add(time.Hour).Unix(), "parent": map[string]any{"subscription_details": map[string]any{"subscription": "sub_1", "metadata": map[string]string{"portal_order": order}}}}
	fake.mu.Lock()
	fake.invoices["in_1"] = monthly
	fake.mu.Unlock()
	if sendEvent(t, b, "evt_sub", "checkout.session.completed", map[string]any{"id": "cs_test_2", "mode": "subscription", "payment_status": "no_payment_required", "amount_total": 0, "currency": "dkk", "subscription": "sub_1"}, webhookSecret) != 200 {
		t.Fatal("subscription completion refused")
	}
	if sendEvent(t, b, "evt_dispute", "charge.dispute.created", map[string]any{"id": "du_1", "payment_intent": "pi_month", "amount": 12500}, webhookSecret) != 500 {
		t.Fatal("a dispute of the portal's own unfunded month was not deferred")
	}
	if sendEvent(t, b, "evt_month", "invoice.paid", monthly, webhookSecret) != 200 {
		t.Fatal("subscription funding refused")
	}
	for _, e := range []struct {
		id, kind string
		object   map[string]any
	}{
		{"evt_early_refund", "charge.refunded", map[string]any{"id": "ch_1", "payment_intent": "pi_one", "amount_refunded": 375000}},
		{"evt_dispute", "charge.dispute.created", map[string]any{"id": "du_1", "payment_intent": "pi_month", "amount": 12500}},
		{"evt_foreign", "charge.refunded", map[string]any{"id": "ch_x", "payment_intent": "pi_other", "amount_refunded": 100}},
		{"evt_zero", "charge.refunded", map[string]any{"id": "ch_y", "payment_intent": "pi_one", "amount_refunded": 0}},
	} {
		if sendEvent(t, b, e.id, e.kind, e.object, webhookSecret) != 200 {
			t.Fatalf("%s refused", e.id)
		}
	}
	var reversals string
	if err := b.pool.QueryRow(b.f.ctx, `SELECT string_agg(period||':'||reason||':'||reference,',' ORDER BY period) FROM portal_charge_reversals`).Scan(&reversals); err != nil {
		t.Fatal(err)
	}
	month := monthPeriod(anchor.In(copenhagen))
	if reversals != month+":disputed:du_1,acceptance:refunded:ch_1" && reversals != "acceptance:refunded:ch_1,"+month+":disputed:du_1" {
		t.Fatalf("reversals differ: %s", reversals)
	}
	for lang, want := range map[string][]string{"en": {"3,750 DKK — refunded", "125 DKK — disputed"}, "da": {"3.750 DKK — refunderet", "125 DKK — bestridt"}} {
		body := receipt(t, b, lang)
		for _, w := range want {
			if !strings.Contains(body, w) {
				t.Fatalf("receipt (%s) does not show %q", lang, w)
			}
		}
	}
	_, body := operatorEndForm(t, b, "reversal-operator")
	if strings.Count(body, "no longer funds the order") != 2 {
		t.Fatal("operator page does not show both reversals")
	}
}

// TestPrivateCardRenewalReportedAgainStaysSettled delivers one paid renewal in
// several events. It funds its month once, and a later withdrawal does not turn
// the repeated report into a second amount to return.
func TestPrivateCardRenewalReportedAgainStaysSettled(t *testing.T) {
	b, _ := subscribedCardOrderWith(t, 0)
	anchor := firstAnchor(firstOfNextMonth(time.Now()), time.Now())
	renewal := func(id string) map[string]any {
		return map[string]any{"id": id, "billing_reason": "subscription_cycle", "amount_paid": 12500, "currency": "dkk", "created": anchor.Add(time.Hour).Unix(), "parent": map[string]any{"subscription_details": map[string]any{"subscription": "sub_1"}}}
	}
	report := func(event, invoice, want string) {
		t.Helper()
		if sendEvent(t, b, event, "invoice.paid", renewal(invoice), webhookSecret) != 200 {
			t.Fatalf("%s refused", event)
		}
		var got string
		if err := b.pool.QueryRow(b.f.ctx, `SELECT concat((SELECT string_agg(provider_ref,',') FROM portal_order_charges WHERE state='settled'),' to return: ',(SELECT string_agg(reference,',') FROM portal_card_money WHERE kind='unfunded'))`).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("after %s: %q, want %q", event, got, want)
		}
	}
	report("evt_paid", "in_1", "in_1 to return: ")
	report("evt_again", "in_1", "in_1 to return: ")
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_order_withdrawals(order_id,client_issuer,client_subject) SELECT id,'https://fixture.invalid','client' FROM portal_orders`)
	report("evt_again_withdrawn", "in_1", "in_1 to return: ")
	// A payment that arrives for the first time after the withdrawal is still returned.
	report("evt_late", "in_2", "in_1 to return: in_2")
}

// TestPrivateCardSubscriptionEndedByStripe records Stripe's own end of a
// subscription, for example after failed renewals, as the last billed month.
func TestPrivateCardSubscriptionEndedByStripe(t *testing.T) {
	b, _ := cardOrderFixture(t, 0, 12500)
	placeCardOrder(t, b)
	ended := time.Date(2027, 3, 14, 9, 0, 0, 0, time.UTC)
	gone := map[string]any{"id": "sub_1", "ended_at": ended.Unix(), "metadata": map[string]string{"portal_order": orderID(t, b)}}
	if sendEvent(t, b, "evt_gone", "customer.subscription.deleted", gone, webhookSecret) != 500 {
		t.Fatal("an end before the subscription's completion was not deferred")
	}
	if sendEvent(t, b, "evt_sub", "checkout.session.completed", map[string]any{"id": "cs_test_1", "mode": "subscription", "payment_status": "no_payment_required", "amount_total": 0, "currency": "dkk", "subscription": "sub_1"}, webhookSecret) != 200 {
		t.Fatal("subscription completion refused")
	}
	if sendEvent(t, b, "evt_gone", "customer.subscription.deleted", gone, webhookSecret) != 200 ||
		sendEvent(t, b, "evt_other", "customer.subscription.deleted", map[string]any{"id": "sub_other", "ended_at": ended.Unix()}, webhookSecret) != 200 {
		t.Fatal("subscription end refused")
	}
	if body := receipt(t, b, "en"); !strings.Contains(body, "Monthly billing ends") || !strings.Contains(body, "after 2027-03") {
		t.Fatal("receipt does not show Stripe's end")
	}
	triageSignIn(t, b, "stripe-end-operator", "operator-workspace", "operator")
	_, body, _ := b.request("GET", "/portal/operator/requests/"+proposalRequestID+"?lang=en", nil, "")
	if !strings.Contains(body, "Monthly billing ends after 2027-03 · Stripe ended the subscription") || strings.Contains(body, "End monthly billing") || strings.Contains(body, "end=hosting") || strings.Contains(body, "Ask Stripe again") {
		t.Fatal("operator page does not show Stripe's end")
	}
}

// TestPrivateCardRetriesAnEndAfterItsMonthPassed covers an operator end that
// Stripe never confirmed before its renewal: asking again ends the
// subscription at once.
func TestPrivateCardRetriesAnEndAfterItsMonthPassed(t *testing.T) {
	b, fake := subscribedCardOrderWith(t, 0)
	// The month before the current UTC month: its renewal, at 00:00 UTC on
	// this month's 1st, has passed. Copenhagen's month begins an hour or two
	// earlier, so its previous month may not have renewed yet
	// (TestPrivateCardEndWaitsForARenewalStillAhead).
	now := time.Now().UTC()
	past := time.Date(now.Year(), now.Month()-1, 1, 0, 0, 0, 0, time.UTC)
	cancelled := time.Date(now.Year(), now.Month(), now.Day()-1, 23, 30, 0, 0, time.UTC)
	fake.mu.Lock()
	fake.cancelTime = cancelled
	fake.mu.Unlock()
	if _, err := migrationDB(t).Exec(t.Context(), `INSERT INTO portal_order_ends(order_id,last_month,source,operator_issuer,operator_subject) VALUES($1,$2,'operator','https://fixture.invalid','earlier-operator')`, orderID(t, b), past); err != nil {
		t.Fatal(err)
	}
	triageSignIn(t, b, "late-end-operator", "operator-workspace", "operator")
	_, body, _ := b.request("GET", "/portal/operator/requests/"+proposalRequestID+"?lang=en", nil, "")
	csrf := csrfInput.FindStringSubmatch(body)
	if len(csrf) != 2 || !strings.Contains(body, "Ask Stripe again") {
		t.Fatal("an unconfirmed past end is not offered again")
	}
	retry := url.Values{"csrf_token": {html.UnescapeString(csrf[1])}, "lang": {"en"}, "order": {orderID(t, b)}, "last_month": {past.Format("2006-01")}}
	if status, _, _ := b.request("POST", orderEndPath, retry, b.site.URL); status != 303 {
		t.Fatalf("retry of a past end refused: %d", status)
	}
	fake.mu.Lock()
	cancels := append([]url.Values(nil), fake.cancels...)
	fake.mu.Unlock()
	if len(cancels) != 1 || cancels[0].Get("subscription") != "sub_1" || cancels[0].Get("immediately") != "true" {
		t.Fatalf("a passed renewal was not ended at once: %v", cancels)
	}
	for _, zone := range []*time.Location{time.UTC, copenhagen} {
		t.Run(zone.String(), func(t *testing.T) {
			cfg := b.pool.Config()
			cfg.AfterConnect = func(_ context.Context, conn *pgx.Conn) error {
				conn.TypeMap().RegisterType(&pgtype.Type{Name: "timestamptz", OID: pgtype.TimestamptzOID, Codec: &pgtype.TimestamptzCodec{ScanLocation: zone}})
				return nil
			}
			pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(pool.Close)
			handler := browserHandler(t, New(pool, b.f.broker, b.flags.NewClient()), b.site.URL+"/portal/callback")
			b.mu.Lock()
			original := b.handler
			b.handler = handler
			b.mu.Unlock()
			t.Cleanup(func() {
				b.mu.Lock()
				b.handler = original
				b.mu.Unlock()
			})
			for _, page := range []struct{ lang, label, retry string }{
				{"en", "Stripe ends the subscription on ", "Ask Stripe again"},
				{"da", "Stripe afslutter abonnementet den ", "Spørg Stripe igen"},
			} {
				path := "/portal/operator/requests/" + proposalRequestID + "?lang=" + page.lang
				status, body, _ := b.request("GET", path, nil, "")
				if status != 200 || !strings.Contains(body, page.label+cancelled.Format("2006-01-02")) || strings.Contains(body, page.retry) {
					t.Fatalf("the immediate end is not shown with its Stripe date in %s (HTTP %d)", page.lang, status)
				}
			}
		})
	}
}

// TestPrivateCardEndWaitsForARenewalStillAhead ends a subscription whose last
// billed month has just ended in Copenhagen, at 00:30 on the 1st, while
// Stripe's renewal at 00:00 UTC is still ahead: it ends at that renewal, which
// then charges nothing, instead of at once.
func TestPrivateCardEndWaitsForARenewalStillAhead(t *testing.T) {
	b, fake := subscribedCardOrderWith(t, 0)
	late := time.Date(2026, 10, 31, 23, 30, 0, 0, time.UTC) // 00:30 on 1 November in Copenhagen
	cfg := *b.svc.cards.Load()
	cfg.Now = func() time.Time { return late }
	b.svc.cards.Store(&cfg)
	if _, err := migrationDB(t).Exec(t.Context(), `INSERT INTO portal_order_ends(order_id,last_month,source,operator_issuer,operator_subject) VALUES($1,'2026-10-01','operator','https://fixture.invalid','earlier-operator')`, orderID(t, b)); err != nil {
		t.Fatal(err)
	}
	if err := b.svc.scheduleCardEnd(t.Context(), orderID(t, b)); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	cancels := append([]url.Values(nil), fake.cancels...)
	fake.mu.Unlock()
	renewal := strconv.FormatInt(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC).Unix(), 10)
	if len(cancels) != 1 || cancels[0].Has("immediately") || cancels[0].Get("cancel_at") != renewal {
		t.Fatalf("an end before Stripe's renewal was not scheduled at it: %v", cancels)
	}
}

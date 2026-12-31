package identity

// cspell:words Beispiel derefter fortrudt fradrag gjort modtog navnet ophøret sagen tilbagebetaler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/stripe"
)

// operatorInbox returns the operator's request list, where money that needs a
// decision has to be visible without opening each request.
func operatorInbox(t *testing.T, b *browserFixture, lang string) string {
	t.Helper()
	status, body, _ := b.request("GET", "/portal/operator/requests?lang="+lang, nil, "")
	if status != http.StatusOK {
		t.Fatalf("operator inbox status=%d", status)
	}
	return body
}

// mustTellOperator checks the text of a line in both languages.
func mustTellOperator(t *testing.T, b *browserFixture, texts map[string]string) {
	t.Helper()
	for lang, want := range texts {
		if !strings.Contains(operatorInbox(t, b, lang), want) {
			t.Errorf("%s: the operator is not told %q", lang, want)
		}
	}
}

// mustClearWhenStripeEnds ends the subscription at Stripe, which settles its line.
func mustClearWhenStripeEnds(t *testing.T, b *browserFixture) {
	t.Helper()
	mustSend(t, b, "evt_gone", "customer.subscription.deleted", map[string]any{"id": "sub_1", "ended_at": time.Now().Unix()})
	if strings.Contains(operatorInbox(t, b, "en"), "payment-attention") {
		t.Error("the line stays after the subscription ended")
	}
}

func paidSession(amount int64, currency string) map[string]any {
	return map[string]any{"id": "cs_test_1", "mode": "payment", "payment_status": "paid", "amount_total": amount, "currency": currency}
}

func mustSend(t *testing.T, b *browserFixture, id, kind string, object map[string]any) {
	t.Helper()
	if status := sendEvent(t, b, id, kind, object, webhookSecret); status != http.StatusOK {
		t.Fatalf("%s answered %d", id, status)
	}
}

func refundSession(t *testing.T, b *browserFixture, fake *fakeStripe, id string, amount, refunded int64) {
	t.Helper()
	fake.mu.Lock()
	fake.intents = map[string]string{"pi_one": "cs_test_1"}
	fake.mu.Unlock()
	mustSend(t, b, id, "charge.refunded", map[string]any{"id": "ch_one", "payment_intent": "pi_one", "amount": amount, "amount_refunded": refunded})
}

// TestOperatorSeesAPaymentAfterAWithdrawal: a customer withdraws while the payment
// page is still open in another window, and then pays. The money has to go back, so
// the operator's list says what to do and by when until Stripe confirms the refund.
func TestOperatorSeesAPaymentAfterAWithdrawal(t *testing.T) {
	b, fake := cardOrderFixture(t, 375000, 0)
	placeCardOrder(t, b)
	withdraw(t, b)
	customer := b.client
	triageSignIn(t, b, "refund-operator", "operator-workspace", "operator")
	if strings.Contains(operatorInbox(t, b, "en"), "payment-attention") {
		t.Fatal("a withdrawal without a payment asks for a refund")
	}
	mustSend(t, b, "evt_late", "checkout.session.completed", paidSession(375000, "dkk"))
	var withdrawn time.Time
	if err := b.pool.QueryRow(t.Context(), `SELECT withdrawn_at FROM portal_order_withdrawals`).Scan(&withdrawn); err != nil {
		t.Fatal(err)
	}
	deadline := withdrawn.In(copenhagen).AddDate(0, 0, 14).Format(time.DateOnly)
	for lang, want := range map[string][]string{
		"en": {"The portal recorded a payment after the withdrawal.", "Record the amount for the work done, and refund the rest of the 3,750 DKK not yet refunded in the Stripe Dashboard by " + deadline + "."},
		"da": {"Portalen registrerede en betaling efter fortrydelsen.", "Registrér beløbet for det udførte arbejde, og tilbagebetal resten af de 3.750 DKK, der ikke er betalt tilbage, i Stripe Dashboard senest " + deadline + "."},
	} {
		page := operatorInbox(t, b, lang)
		_, detail, _ := b.request("GET", "/portal/operator/requests/"+proposalRequestID+"?lang="+lang, nil, "")
		for _, text := range want {
			if !strings.Contains(page, text) || !strings.Contains(detail, text) {
				t.Errorf("%s: the operator is not told %q", lang, text)
			}
		}
		if !strings.Contains(page, "/portal/operator/requests/"+proposalRequestID) {
			t.Errorf("%s: the line does not lead to the request", lang)
		}
	}
	// Nothing was done, so all of it goes back.
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_withdrawal_settlements(order_id,owed_minor,operator_issuer,operator_subject) SELECT id,0,'https://fixture.invalid','operator' FROM portal_orders`)
	if !strings.Contains(operatorInbox(t, b, "en"), "Refund 3,750 DKK in the Stripe Dashboard by "+deadline+".") {
		t.Error("the amount to refund is not named once the work done is recorded")
	}
	// Closing the project doesn't end what is owed.
	fixtureExec(t, migrationDB(t), archiveListedProject, proposalRequestID)
	fixtureExec(t, migrationDB(t), `UPDATE portal_order_withdrawals SET withdrawn_at=withdrawn_at-interval '20 days'`)
	if !strings.Contains(operatorInbox(t, b, "en"), "at once. The deadline was ") {
		t.Error("a missed deadline is not named")
	}
	refundSession(t, b, fake, "evt_refund_part", 375000, 100050)
	if !strings.Contains(operatorInbox(t, b, "en"), "Refund 2,749.50 DKK in the Stripe Dashboard") {
		t.Error("a partial refund hides or misstates the rest")
	}
	operator := b.client
	b.client = customer
	for lang, want := range map[string]string{"en": "3,750 DKK — paid, 1,000.50 DKK refunded", "da": "3.750 DKK — betalt, 1.000,50 DKK refunderet"} {
		if page := receipt(t, b, lang); !strings.Contains(page, want) {
			t.Errorf("%s: the customer is not told how much was refunded", lang)
		}
	}
	b.client = operator
	refundSession(t, b, fake, "evt_refunded", 375000, 375000)
	if strings.Contains(operatorInbox(t, b, "en"), "payment-attention") {
		t.Error("the line stays after Stripe confirmed the refund")
	}
	b.client = customer
	if page := receipt(t, b, "en"); !strings.Contains(page, "3,750 DKK — refunded") {
		t.Error("a full refund is not shown to the customer")
	}
	if status, _, _ := b.request("GET", "/portal/operator/requests", nil, ""); status == http.StatusOK {
		t.Error("a customer reads the operator's list")
	}
}

// TestWithdrawalClosesOpenPaymentPages keeps the late payment rare: Stripe is asked
// to close the pages, and a failure there never stops the withdrawal.
func TestWithdrawalClosesOpenPaymentPages(t *testing.T) {
	for _, fail := range []bool{false, true} {
		b, fake := cardOrderFixture(t, 375000, 12500)
		placeCardOrder(t, b)
		fake.mu.Lock()
		fake.failExpire = fail
		fake.mu.Unlock()
		withdraw(t, b)
		fake.mu.Lock()
		closed := strings.Join(fake.expired, ",")
		fake.mu.Unlock()
		if closed != "cs_test_1,cs_test_2" {
			t.Errorf("fail=%t: closed payment pages: %q", fail, closed)
		}
		if withdrawn, _, _ := withdrawal(t, b); !withdrawn {
			t.Error("the withdrawal is not recorded")
		}
	}
}

// TestOperatorSeesAPaymentThatDoesNotMatch: a wrong amount or currency funds nothing.
// Before, only the server log said so, while the customer read that they had paid.
func TestOperatorSeesAPaymentThatDoesNotMatch(t *testing.T) {
	for name, session := range map[string]map[string]any{"amount": paidSession(100, "dkk"), "currency": paidSession(375000, "eur")} {
		t.Run(name, func(t *testing.T) {
			b, fake := cardOrderFixture(t, 375000, 0)
			placeCardOrder(t, b)
			customer := b.client
			mustSend(t, b, "evt_wrong", "checkout.session.completed", session)
			if len(chargeStates(t, b)) != 0 {
				t.Fatal("a wrong payment funded the order")
			}
			paid := map[string]string{"amount": "1 DKK", "currency": "3750 EUR"}[name]
			triageSignIn(t, b, "mismatch-operator", "operator-workspace", "operator")
			mustTellOperator(t, b, map[string]string{
				"en": "A card payment does not match the order. Find <code>cs_test_1</code> in the Stripe Dashboard and refund " + paid + ". The customer can then pay again.",
				"da": "En kortbetaling passer ikke til ordren. Find <code>cs_test_1</code> i Stripe Dashboard, og tilbagebetal " + paid + ". Derefter kan kunden betale igen.",
			})
			amount := session["amount_total"].(int64)
			if amount > 1 {
				refundSession(t, b, fake, "evt_part", amount, 1)
				if !strings.Contains(operatorInbox(t, b, "en"), "payment-attention") {
					t.Error("a partial refund removed the line")
				}
			}
			refundSession(t, b, fake, "evt_all", amount, amount)
			if strings.Contains(operatorInbox(t, b, "en"), "payment-attention") {
				t.Error("the line stays after the refund")
			}
			b.client = customer
			if !strings.Contains(receipt(t, b, "en"), "Start card payment") {
				t.Error("the customer cannot pay the right amount after the refund")
			}
		})
	}
}

// TestAMismatchOnAWithdrawnOrderInvitesNoNewPayment: that customer cannot pay again.
func TestAMismatchOnAWithdrawnOrderInvitesNoNewPayment(t *testing.T) {
	b, _ := cardOrderFixture(t, 375000, 0)
	placeCardOrder(t, b)
	withdraw(t, b)
	mustSend(t, b, "evt_wrong_late", "checkout.session.completed", paidSession(100, "dkk"))
	triageSignIn(t, b, "late-mismatch-operator", "operator-workspace", "operator")
	for lang, again := range map[string]string{"en": "pay again", "da": "betale igen"} {
		if page := operatorInbox(t, b, lang); !strings.Contains(page, "cs_test_1") || strings.Contains(page, again) || !strings.Contains(page, time.Now().In(copenhagen).AddDate(0, 0, 14).Format(time.DateOnly)) {
			t.Errorf("%s: the line is missing or invites a new payment", lang)
		}
	}
}

// TestOperatorSeesASubscriptionThatMayStillCharge covers money taken after the end:
// such a renewal funds nothing, so an unconfirmed end must not go unnoticed.
func TestOperatorSeesASubscriptionThatMayStillCharge(t *testing.T) {
	b, fake := subscribedCardOrder(t)
	fake.mu.Lock()
	fake.failCancel = true
	fake.mu.Unlock()
	withdraw(t, b)
	triageSignIn(t, b, "subscription-operator", "operator-workspace", "operator")
	mustTellOperator(t, b, map[string]string{
		"en": "Stripe has not confirmed that the monthly payment has ended. End <code>sub_1</code> in the Stripe Dashboard.",
		"da": "Stripe har ikke bekræftet, at den månedlige betaling er ophørt. Afslut <code>sub_1</code> i Stripe Dashboard.",
	})
	mustClearWhenStripeEnds(t, b)
}

// TestInvoicePaidBeforeAWithdrawalIsListed covers a bank transfer, whose refund the
// portal cannot see.
func TestInvoicePaidBeforeAWithdrawalIsListed(t *testing.T) {
	b, _ := withdrawnPaidEarlyStart(t)
	triageSignIn(t, b, "invoice-refund-operator", "operator-workspace", "operator")
	page := operatorInbox(t, b, "en")
	if !strings.Contains(page, "not yet refunded by bank transfer, with a credit note in Numina, by ") || !strings.Contains(page, "The portal cannot see this refund, so the line stays for 60 days.") {
		t.Error("the operator is not told to refund a paid invoice")
	}
	fixtureExec(t, migrationDB(t), `UPDATE portal_order_withdrawals SET withdrawn_at=withdrawn_at-interval '61 days'`)
	fixtureExec(t, migrationDB(t), `UPDATE portal_order_charges SET settled_at=settled_at-interval '61 days'`)
	if strings.Contains(operatorInbox(t, b, "en"), "payment-attention") {
		t.Error("the line never ends")
	}
}

// TestInvoiceMailAfterAWithdrawalNamesTheRefund: the customer gets the invoice of a
// payment that will be returned.
func TestInvoiceMailAfterAWithdrawalNamesTheRefund(t *testing.T) {
	for danish, want := range map[bool]string{
		true:  "Du har fortrudt aftalen. Vi tilbagebetaler det, du har betalt, med fradrag af en eventuel betaling for udført arbejde, uden unødig forsinkelse og senest 14 dage efter, at vi modtog din fortrydelse.",
		false: "You have withdrawn from the agreement. We refund what you have paid, less any payment for work done, without undue delay and within 14 days of receiving your withdrawal.",
	} {
		item := invoiceMail{Order: "ORDER", Period: "acceptance", Request: "REQUEST", GrossMinor: 375000, Danish: danish, Treatment: vatDanish}
		if strings.Contains(invoiceMessage(item, "1", "a@example.invalid", "https://portal.invalid", nil).Body, want) {
			t.Error("an ordinary invoice names a refund")
		}
		item.Withdrawn = true
		if !strings.Contains(invoiceMessage(item, "1", "a@example.invalid", "https://portal.invalid", nil).Body, want) {
			t.Error("the invoice after a withdrawal names no refund")
		}
	}
}

// TestReverseChargeNoteAsksWhoseNumberItIs: the operator compares the number with the
// customer before work starts.
func TestReverseChargeNoteAsksWhoseNumberItIs(t *testing.T) {
	checked := time.Now()
	sale := saleVAT{Treatment: vatEUReverse, Country: "DE", Number: "DE123456789", Checked: &checked}
	if en, da := sale.OperatorNote("en"), sale.OperatorNote("da"); !strings.HasSuffix(en, "VIES gives no name. Confirm that the number is the customer's before work starts.") ||
		!strings.HasSuffix(da, "VIES oplyser ikke navnet. Få bekræftet, at nummeret er kundens, før arbejdet begynder.") {
		t.Errorf("a number without a name: %q, %q", en, da)
	}
	sale.Name = "Beispiel GmbH"
	if en, da := sale.OperatorNote("en"), sale.OperatorNote("da"); !strings.HasSuffix(en, "Check that the name is the customer's company before work starts.") ||
		!strings.HasSuffix(da, "Kontrollér, at navnet er kundens virksomhed, før arbejdet begynder.") {
		t.Errorf("a number with a name: %q, %q", en, da)
	}
}

// paidRenewal is Stripe's event for a month it charged, and its refund's lookup.
func paidRenewal(t *testing.T, b *browserFixture, fake *fakeStripe, at time.Time, amount int64) map[string]any {
	t.Helper()
	invoice := map[string]any{"id": "in_renewal", "billing_reason": "subscription_cycle", "amount_paid": amount, "currency": "dkk", "created": at.Unix(),
		"parent": map[string]any{"subscription_details": map[string]any{"subscription": "sub_1", "metadata": map[string]any{"portal_order": orderID(t, b)}}}}
	fake.mu.Lock()
	fake.intents = map[string]string{"pi_renewal": "in_renewal"}
	fake.invoices = map[string]map[string]any{"in_renewal": invoice}
	fake.mu.Unlock()
	return invoice
}

func renewalRefund(refunded int64) map[string]any {
	return map[string]any{"id": "ch_renewal", "payment_intent": "pi_renewal", "amount_refunded": refunded}
}

// TestOperatorSeesARenewalAfterTheWithdrawal: that month pays for nothing. Its refund
// waits for the payment when Stripe reports the two in the other order.
func TestOperatorSeesARenewalAfterTheWithdrawal(t *testing.T) {
	b, fake := subscribedCardOrder(t)
	withdraw(t, b)
	invoice := paidRenewal(t, b, fake, time.Now().AddDate(0, 2, 0), 12500)
	if sendEvent(t, b, "evt_renewal_refund", "charge.refunded", renewalRefund(12500), webhookSecret) != http.StatusInternalServerError {
		t.Error("a refund before its payment was dropped")
	}
	mustSend(t, b, "evt_renewal", "invoice.paid", invoice)
	triageSignIn(t, b, "renewal-operator", "operator-workspace", "operator")
	if !strings.Contains(operatorInbox(t, b, "en"), "Find <code>in_renewal</code> in the Stripe Dashboard and refund 125 DKK by ") {
		t.Error("a month charged after the withdrawal is not listed")
	}
	mustSend(t, b, "evt_renewal_refund", "charge.refunded", renewalRefund(12500))
	if strings.Contains(operatorInbox(t, b, "en"), "payment-attention") {
		t.Error("the line stays after the refund")
	}
}

// TestOperatorSeesAMonthWithTheWrongAmount: it is listed with what is left to refund,
// and its refund is accepted at the first attempt.
func TestOperatorSeesAMonthWithTheWrongAmount(t *testing.T) {
	b, fake := subscribedCardOrder(t)
	at := currentMonth(time.Now()).AddDate(0, 1, 0).Add(time.Hour)
	mustSend(t, b, "evt_renewal", "invoice.paid", paidRenewal(t, b, fake, at, 9900))
	triageSignIn(t, b, "wrong-month-operator", "operator-workspace", "operator")
	month := at.Format("2006-01")
	mustTellOperator(t, b, map[string]string{
		"en": "Find <code>in_renewal</code> in the Stripe Dashboard and refund 99 DKK. The payment for " + month + " is still missing.",
		"da": "Find <code>in_renewal</code> i Stripe Dashboard, og tilbagebetal 99 DKK. Betalingen for " + month + " mangler stadig.",
	})
	mustSend(t, b, "evt_part", "charge.refunded", renewalRefund(4900))
	if !strings.Contains(operatorInbox(t, b, "en"), "refund 50 DKK.") {
		t.Error("a partial refund hides or misstates the rest")
	}
	mustSend(t, b, "evt_all", "charge.refunded", renewalRefund(9900))
	if strings.Contains(operatorInbox(t, b, "en"), "payment-attention") {
		t.Error("the line stays after the refund")
	}
}

// TestPaymentAttentionStaysCheapToPlan: above an estimated cost of 100,000 PostgreSQL
// compiles the query first, which takes seconds on every page. Not every local
// PostgreSQL can compile, so the estimate is what is checked.
func TestPaymentAttentionStaysCheapToPlan(t *testing.T) {
	b, _ := subscribedCardOrder(t)
	mustStayCheapToPlan(t, b, paymentAttentionRows, "issuer", "subject", "", "")
}

// TestCollectionStaysCheapToPlan: the project pages read this query on every visit.
func TestCollectionStaysCheapToPlan(t *testing.T) {
	b, _ := subscribedCardOrder(t)
	mustStayCheapToPlan(t, b, collectionQuery, "request", "client", "issuer", "subject", "00000000-0000-0000-0000-000000000000", false)
}

func mustStayCheapToPlan(t *testing.T, b *browserFixture, query string, args ...any) {
	t.Helper()
	var plan []struct {
		Plan struct {
			Cost float64 `json:"Total Cost"`
		}
	}
	if err := b.pool.QueryRow(t.Context(), `EXPLAIN (FORMAT JSON) `+query, args...).Scan(&plan); err != nil {
		t.Fatal(err)
	}
	if len(plan) != 1 || plan[0].Plan.Cost <= 0 || plan[0].Plan.Cost > 10000 {
		t.Errorf("one order's estimate is %+v", plan)
	}
}

// disputeMonth reports a dispute of the renewal's payment, or how it ended.
func disputeMonth(t *testing.T, b *browserFixture, id, event, status string, amount int64) {
	t.Helper()
	mustSend(t, b, id, "charge.dispute."+event, map[string]any{"id": "du_renewal", "payment_intent": "pi_renewal", "amount": amount, "status": status})
}

// TestADisputeKeepsTheLineUntilItIsLost: an inquiry moves no money and a won dispute
// gives it back, so only a lost one counts as returned.
func TestADisputeKeepsTheLineUntilItIsLost(t *testing.T) {
	b, fake := subscribedCardOrder(t)
	mustSend(t, b, "evt_renewal", "invoice.paid", paidRenewal(t, b, fake, currentMonth(time.Now()).AddDate(0, 1, 0).Add(time.Hour), 9900))
	disputeMonth(t, b, "evt_inquiry", "created", "warning_needs_response", 9900)
	triageSignIn(t, b, "dispute-operator", "operator-workspace", "operator")
	warned := map[string]string{
		"en": "The customer has disputed the payment with their bank. Check the case in Stripe before you refund anything. A card payment does not match the order. Find <code>in_renewal</code> in the Stripe Dashboard and refund 99 DKK.",
		"da": "Kunden har gjort indsigelse mod betalingen hos sin bank. Se sagen i Stripe, før du betaler noget tilbage. En kortbetaling passer ikke til ordren. Find <code>in_renewal</code> i Stripe Dashboard, og tilbagebetal 99 DKK.",
	}
	mustTellOperator(t, b, warned)
	disputeMonth(t, b, "evt_won", "closed", "won", 9900)
	mustTellOperator(t, b, warned)
	mustSend(t, b, "evt_part", "charge.refunded", renewalRefund(4900))
	disputeMonth(t, b, "evt_lost_part", "closed", "lost", 2000)
	if !strings.Contains(operatorInbox(t, b, "en"), "refund 30 DKK.") {
		t.Error("a refund and a lost dispute are not both counted")
	}
	mustSend(t, b, "evt_rest", "charge.refunded", renewalRefund(7900))
	if strings.Contains(operatorInbox(t, b, "en"), "payment-attention") {
		t.Error("the line stays after all of it went back")
	}
}

// withdrawnPaidOrder is a withdrawn order with 3,750 DKK paid and 750 DKK owed for the
// work done.
func withdrawnPaidOrder(t *testing.T) (*browserFixture, *fakeStripe) {
	t.Helper()
	b, fake := cardOrderFixture(t, 375000, 0)
	placeCardOrder(t, b)
	mustSend(t, b, "evt_paid", "checkout.session.completed", paidSession(375000, "dkk"))
	withdraw(t, b)
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_withdrawal_settlements(order_id,owed_minor,operator_issuer,operator_subject) SELECT id,75000,'https://fixture.invalid','operator' FROM portal_orders`)
	return b, fake
}

// TestOperatorSeesALateRefundFailure restores only the refund that failed.
func TestOperatorSeesALateRefundFailure(t *testing.T) {
	b, fake := withdrawnPaidOrder(t)
	triageSignIn(t, b, "failed-refund-operator", "operator-workspace", "operator")
	mustTellOperator(t, b, map[string]string{
		"en": "Refund 3,000 DKK in the Stripe Dashboard",
		"da": "Tilbagebetal 3.000 DKK i Stripe Dashboard",
	})
	refundSession(t, b, fake, "evt_first_refund", 375000, 100000)
	refundSession(t, b, fake, "evt_second_refund", 375000, 300000)
	if strings.Contains(operatorInbox(t, b, "en"), `class="payment-attention"`) {
		t.Fatal("the owed line stays after Stripe reports both refunds")
	}

	const reason = "expired_or_canceled_card"
	failed := map[string]any{
		"id": "re_first", "charge": "ch_one", "payment_intent": "pi_one", "amount": 100000,
		"currency": "dkk", "status": "failed", "failure_reason": reason,
	}
	succeeded := map[string]any{
		"id": "re_second", "charge": "ch_one", "payment_intent": "pi_one", "amount": 200000,
		"currency": "dkk", "status": "succeeded",
	}
	var replaced atomic.Bool
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/refunds" {
			fake.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet || r.URL.Query().Get("charge") != "ch_one" || r.URL.Query().Get("limit") != "100" ||
			r.Header.Get("Authorization") != "Bearer rk_test_fixture" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		refunds := []map[string]any{succeeded, failed}
		if replaced.Load() {
			refunds = append([]map[string]any{{"id": "re_replacement", "charge": "ch_one", "payment_intent": "pi_one", "amount": 100000,
				"currency": "dkk", "status": "succeeded"}}, refunds...)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": refunds, "has_more": false})
	}))
	t.Cleanup(provider.Close)
	api, err := stripe.New(provider.URL, "rk_test_fixture", provider.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	billing := *b.svc.cardBilling()
	billing.Stripe = api
	if err := b.svc.EnableCardBilling(billing); err != nil {
		t.Fatal(err)
	}

	assertOwed := func(phase string) {
		t.Helper()
		_, section, _ := strings.Cut(operatorInbox(t, b, "en"), `<section class="payment-attention"`)
		section, _, _ = strings.Cut(section, "</section>")
		if strings.Count(section, "<li>") != 1 || !strings.Contains(section, "Refund 1,000 DKK in the Stripe Dashboard") ||
			!strings.Contains(section, "A previous card refund failed") || !strings.Contains(section, reason) {
			t.Errorf("%s: want one line asking for the failed 1,000 DKK refund and showing reason %q", phase, reason)
		}
	}
	for _, delivery := range []struct{ phase, event string }{
		{"first delivery", "evt_failed_refund"},
		{"same event replayed", "evt_failed_refund"},
		{"same refund in another event", "evt_failed_refund_again"},
	} {
		mustSend(t, b, delivery.event, "refund.failed", failed)
		assertOwed(delivery.phase)
	}
	refundSession(t, b, fake, "evt_old_charge_snapshot", 375000, 300000)
	assertOwed("delayed charge.refunded")
	replaced.Store(true)
	refundSession(t, b, fake, "evt_replacement_refund", 375000, 300000)
	if strings.Contains(operatorInbox(t, b, "en"), `class="payment-attention"`) {
		t.Fatal("the owed line stays after Stripe confirms the replacement refund")
	}
}

// TestADisputeOnAWithdrawnOrderKeepsTheRest covers a payment that funded its order.
func TestADisputeOnAWithdrawnOrderKeepsTheRest(t *testing.T) {
	b, fake := withdrawnPaidOrder(t)
	fake.mu.Lock()
	fake.intents = map[string]string{"pi_one": "cs_test_1"}
	fake.mu.Unlock()
	dispute := map[string]any{"id": "du_one", "payment_intent": "pi_one", "amount": 100000, "status": "needs_response"}
	mustSend(t, b, "evt_dispute", "charge.dispute.created", dispute)
	triageSignIn(t, b, "withdrawn-dispute-operator", "operator-workspace", "operator")
	mustTellOperator(t, b, map[string]string{
		"en": "Check the case in Stripe before you refund anything. The customer has withdrawn. Refund 3,000 DKK",
		"da": "Se sagen i Stripe, før du betaler noget tilbage. Kunden har fortrudt. Tilbagebetal 3.000 DKK",
	})
	dispute["status"] = "lost"
	mustSend(t, b, "evt_lost", "charge.dispute.closed", dispute)
	if !strings.Contains(operatorInbox(t, b, "en"), "Refund 2,000 DKK") {
		t.Error("the money a lost dispute took is still asked for")
	}
	// Another dispute of the same amount, lost as it opens and reported twice.
	dispute["id"] = "du_two"
	mustSend(t, b, "evt_two", "charge.dispute.created", dispute)
	mustSend(t, b, "evt_two_closed", "charge.dispute.closed", dispute)
	if !strings.Contains(operatorInbox(t, b, "en"), "Refund 1,000 DKK") {
		t.Error("two lost disputes of the same amount are not each counted once")
	}
}

// checkoutStates returns what the order page says about each card payment.
func checkoutStates(t *testing.T, b *browserFixture, lang string) string {
	t.Helper()
	_, list, found := strings.Cut(receipt(t, b, lang), `<ul class="request-list order-checkouts"`)
	if !found {
		t.Fatal("the order page lists no card payments")
	}
	list, _, _ = strings.Cut(list, "</ul>")
	return list
}

// endOrderNow ends the order's monthly billing with the current month.
func endOrderNow(t *testing.T) {
	t.Helper()
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_order_ends(order_id,last_month,source,operator_issuer,operator_subject)
 SELECT id,$1,'operator','https://fixture.invalid','operator' FROM portal_orders`, currentMonth(time.Now()))
}

// TestAnEndedMonthlyCardPaymentIsNotCalledPaid: setting it up charges nothing.
func TestAnEndedMonthlyCardPaymentIsNotCalledPaid(t *testing.T) {
	b, _ := subscribedCardOrderWith(t, 0)
	endOrderNow(t)
	for lang, texts := range map[string][2]string{"en": {">Cancelled<", "Paid"}, "da": {">Opsagt<", "Betalt"}} {
		if states := checkoutStates(t, b, lang); !strings.Contains(states, texts[0]) || strings.Contains(states, texts[1]) {
			t.Errorf("%s: an ended monthly payment reads %q", lang, states)
		}
	}
}

// TestAnEndedInvoiceOrderAnnouncesNoMoreInvoices covers the order's monthly amount.
func TestAnEndedInvoiceOrderAnnouncesNoMoreInvoices(t *testing.T) {
	b := billingFixture(t)
	placeInvoiceOrder(t, b)
	announced := map[string]string{"en": "invoiced in advance on the 1st of each month from", "da": "faktureres forud den 1. i hver måned fra"}
	for lang, text := range announced {
		if !strings.Contains(receipt(t, b, lang), text) {
			t.Fatalf("%s: a running order does not say when it is invoiced", lang)
		}
	}
	endOrderNow(t)
	for lang, text := range announced {
		if strings.Contains(receipt(t, b, lang), text) {
			t.Errorf("%s: an ended order still announces monthly invoices", lang)
		}
	}
}

// TestAReturnedCardPaymentIsNotCalledPaid: the payment row agrees with the charge below it.
func TestAReturnedCardPaymentIsNotCalledPaid(t *testing.T) {
	b, fake := cardOrderFixture(t, 375000, 0)
	placeCardOrder(t, b)
	mustSend(t, b, "evt_paid", "checkout.session.completed", paidSession(375000, "dkk"))
	reads := func(en, da string) {
		t.Helper()
		for lang, want := range map[string]string{"en": en, "da": da} {
			if states := checkoutStates(t, b, lang); !strings.Contains(states, "<span>"+want+"</span>") {
				t.Errorf("%s: the payment does not read %q: %s", lang, want, states)
			}
		}
	}
	reads("Paid", "Betalt")
	refundSession(t, b, fake, "evt_part", 375000, 100000)
	reads("Paid, 1,000 DKK refunded", "Betalt, 1.000 DKK refunderet")
	refundSession(t, b, fake, "evt_all", 375000, 375000)
	reads("Refunded", "Refunderet")
}

// TestADisputedCardPaymentIsNotCalledPaid covers the bank's case instead of a refund.
func TestADisputedCardPaymentIsNotCalledPaid(t *testing.T) {
	b, fake := cardOrderFixture(t, 375000, 0)
	placeCardOrder(t, b)
	mustSend(t, b, "evt_paid", "checkout.session.completed", paidSession(375000, "dkk"))
	fake.mu.Lock()
	fake.intents = map[string]string{"pi_one": "cs_test_1"}
	fake.mu.Unlock()
	mustSend(t, b, "evt_dispute", "charge.dispute.created", map[string]any{"id": "du_one", "payment_intent": "pi_one", "amount": 375000, "status": "needs_response"})
	if states := checkoutStates(t, b, "en"); !strings.Contains(states, "<span>Disputed</span>") {
		t.Errorf("a disputed payment reads %q", states)
	}
}

// TestAWrongPaymentKeepsThePageClosedUntilAllOfItIsBack: neither a dispute nor a
// partial refund lets the customer pay a second time.
func TestAWrongPaymentKeepsThePageClosedUntilAllOfItIsBack(t *testing.T) {
	b, fake := cardOrderFixture(t, 375000, 0)
	placeCardOrder(t, b)
	mustSend(t, b, "evt_wrong", "checkout.session.completed", paidSession(370000, "dkk"))
	state := func(want string) {
		t.Helper()
		var got string
		if err := b.pool.QueryRow(t.Context(), `SELECT state FROM portal_card_checkouts WHERE session_id='cs_test_1'`).Scan(&got); err != nil || got != want {
			t.Errorf("the payment page is %q, not %q: %v", got, want, err)
		}
	}
	refundSession(t, b, fake, "evt_part", 370000, 100000)
	state("paid")
	mustSend(t, b, "evt_dispute", "charge.dispute.created", map[string]any{"id": "du_one", "payment_intent": "pi_one", "amount": 370000, "status": "warning_needs_response"})
	state("paid")
	refundSession(t, b, fake, "evt_all", 370000, 370000)
	state("closed")
}

// TestAnEndDoneInStripeClearsItsLine covers an operator's end that Stripe did not
// confirm at first and that was then done in the Stripe Dashboard.
func TestAnEndDoneInStripeClearsItsLine(t *testing.T) {
	b, _ := subscribedCardOrder(t)
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_order_ends(order_id,last_month,source,operator_issuer,operator_subject)
 SELECT id,date_trunc('month',now() AT TIME ZONE 'UTC')::date,'operator','https://fixture.invalid','operator' FROM portal_orders`)
	triageSignIn(t, b, "dashboard-end-operator", "operator-workspace", "operator")
	month := time.Now().UTC().Format("2006-01")
	mustTellOperator(t, b, map[string]string{
		"en": "Stripe has not confirmed that the monthly payment ends after " + month + ". In the Stripe Dashboard, end <code>sub_1</code> after that month.",
		"da": "Stripe har ikke bekræftet, at den månedlige betaling ophører efter " + month + ". Afslut <code>sub_1</code> efter den måned i Stripe Dashboard.",
	})
	mustClearWhenStripeEnds(t, b)
}

// TestWithdrawalEndsTheSubscriptionBeforeClosingPages: a slow answer about a payment
// page must not use up the time for ending the subscription.
func TestWithdrawalEndsTheSubscriptionBeforeClosingPages(t *testing.T) {
	b, fake := subscribedCardOrder(t)
	withdraw(t, b)
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.expired) == 0 || !fake.endedFirst {
		t.Errorf("closed %v, subscription ended first: %t", fake.expired, fake.endedFirst)
	}
}

// TestAWithdrawalAfterTheSubscriptionEndedAsksForNothing: the end was scheduled, Stripe
// ended the subscription sooner, and the customer withdraws after that.
func TestAWithdrawalAfterTheSubscriptionEndedAsksForNothing(t *testing.T) {
	b, fake := subscribedCardOrder(t)
	db := migrationDB(t)
	fixtureExec(t, db, `UPDATE portal_orders SET monthly_from=(date_trunc('month',now() AT TIME ZONE 'UTC')-interval '1 month')::date`)
	fixtureExec(t, db, `INSERT INTO portal_order_ends(order_id,last_month,source,operator_issuer,operator_subject)
 SELECT id,(date_trunc('month',now() AT TIME ZONE 'UTC')+interval '1 month')::date,'operator','https://fixture.invalid','operator' FROM portal_orders`)
	fixtureExec(t, db, `INSERT INTO portal_card_cancellations(subscription_id,order_id,cancel_at) SELECT 'sub_1',id,now()+interval '40 days' FROM portal_orders`)
	fake.mu.Lock()
	fake.ended = time.Now().Add(-time.Hour).Unix()
	fake.mu.Unlock()
	mustSend(t, b, "evt_gone", "customer.subscription.deleted", map[string]any{"id": "sub_1", "ended_at": fake.ended})
	withdraw(t, b)
	triageSignIn(t, b, "ended-first-operator", "operator-workspace", "operator")
	if strings.Contains(operatorInbox(t, b, "en"), "payment-attention") {
		t.Error("the operator is asked to end a subscription that has already ended")
	}
}

func TestCardRefundFailureChangesBothCustomerPaymentRows(t *testing.T) {
	b, fake := cardOrderFixture(t, 375000, 0)
	placeCardOrder(t, b)
	mustSend(t, b, "evt_paid", "checkout.session.completed", paidSession(375000, "dkk"))
	refundSession(t, b, fake, "evt_all", 375000, 375000)
	owner := migrationDB(t)
	for _, tc := range []struct {
		event  string
		amount int64
		en, da string
	}{
		{"evt_failed", 0, "refund failed", "tilbagebetalingen mislykkedes"},
		{"evt_partial", 100000, "1,000 DKK refunded", "1.000 DKK refunderet"},
		{"evt_replaced", 375000, "refunded", "refunderet"},
	} {
		fixtureExec(t, owner, `WITH e AS (INSERT INTO portal_stripe_events(id,type) VALUES($1,'refund.failed') RETURNING id)
 INSERT INTO portal_card_refund_observations(event_id,order_id,reference,charge,amount_minor,failure_reason)
 SELECT e.id,c.order_id,c.provider_ref,'ch_one',$2,'declined' FROM e,portal_order_charges c WHERE c.period='acceptance'`, tc.event, tc.amount)
		for lang, want := range map[string]string{"en": tc.en, "da": tc.da} {
			page := strings.ToLower(receipt(t, b, lang))
			if strings.Count(page, strings.ToLower(want)) < 2 {
				t.Errorf("%s: the charge and checkout should both say %q after %s", lang, want, tc.event)
			}
		}
	}
}

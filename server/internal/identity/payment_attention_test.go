package identity

// cspell:words Beispiel derefter fortrudt fradrag modtog navnet ophøret tilbagebetaler

import (
	"net/http"
	"strings"
	"testing"
	"time"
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
		"en": {"The customer withdrew and then paid 3750 DKK.", "Record the amount for the work done, and refund the rest in the Stripe Dashboard by " + deadline + "."},
		"da": {"Kunden fortrød og betalte derefter 3750 DKK.", "Registrér beløbet for det udførte arbejde, og tilbagebetal resten i Stripe Dashboard senest " + deadline + "."},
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
	if !strings.Contains(operatorInbox(t, b, "en"), "Refund 3750 DKK in the Stripe Dashboard by "+deadline+".") {
		t.Error("the amount to refund is not named once the work done is recorded")
	}
	fixtureExec(t, migrationDB(t), `UPDATE portal_order_withdrawals SET withdrawn_at=withdrawn_at-interval '20 days'`)
	if !strings.Contains(operatorInbox(t, b, "en"), "at once. The deadline was ") {
		t.Error("a missed deadline is not named")
	}
	refundSession(t, b, fake, "evt_refunded", 375000, 375000)
	if strings.Contains(operatorInbox(t, b, "en"), "payment-attention") {
		t.Error("the line stays after Stripe confirmed the refund")
	}
	b.client = customer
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
			triageSignIn(t, b, "mismatch-operator", "operator-workspace", "operator")
			for lang, want := range map[string]string{
				"en": "A card payment does not match the order of 3750 DKK. Find <code>cs_test_1</code> in the Stripe Dashboard and refund all of it. The customer can then pay again.",
				"da": "En kortbetaling passer ikke til ordren på 3750 DKK. Find <code>cs_test_1</code> i Stripe Dashboard, og tilbagebetal det hele. Derefter kan kunden betale igen.",
			} {
				if !strings.Contains(operatorInbox(t, b, lang), want) {
					t.Errorf("%s: the operator is not told", lang)
				}
			}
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
		if page := operatorInbox(t, b, lang); !strings.Contains(page, "cs_test_1") || strings.Contains(page, again) {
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
	for lang, want := range map[string]string{
		"en": "Stripe has not confirmed that the monthly payment has ended. End <code>sub_1</code> in the Stripe Dashboard, and refund anything charged after the end.",
		"da": "Stripe har ikke bekræftet, at den månedlige betaling er ophørt. Afslut <code>sub_1</code> i Stripe Dashboard, og tilbagebetal det, der er trukket efter ophøret.",
	} {
		if !strings.Contains(operatorInbox(t, b, lang), want) {
			t.Errorf("%s: the operator is not told", lang)
		}
	}
	mustSend(t, b, "evt_gone", "customer.subscription.deleted", map[string]any{"id": "sub_1", "ended_at": time.Now().Unix()})
	if strings.Contains(operatorInbox(t, b, "en"), "payment-attention") {
		t.Error("the line stays after the subscription ended")
	}
}

// TestOperatorSeesAMissingMonth: a month Stripe did not collect, or collected at
// another amount, funds nothing.
func TestOperatorSeesAMissingMonth(t *testing.T) {
	b, _ := subscribedCardOrder(t)
	triageSignIn(t, b, "month-operator", "operator-workspace", "operator")
	if strings.Contains(operatorInbox(t, b, "en"), "payment-attention") {
		t.Fatal("a month that has not begun is missing")
	}
	db := migrationDB(t)
	fixtureExec(t, db, `UPDATE portal_orders SET monthly_from=(date_trunc('month',now() AT TIME ZONE 'UTC')-interval '1 month')::date`)
	fixtureExec(t, db, `UPDATE portal_card_checkouts SET updated_at=now()-interval '70 days'`)
	month := currentMonth(time.Now()).AddDate(0, -1, 0).Format("2006-01")
	for lang, want := range map[string]string{
		"en": "No matching card payment for " + month + ". Check <code>sub_1</code> in the Stripe Dashboard.",
		"da": "Der mangler en kortbetaling, der passer, for " + month + ". Kontrollér <code>sub_1</code> i Stripe Dashboard.",
	} {
		if !strings.Contains(operatorInbox(t, b, lang), want) {
			t.Errorf("%s: the operator is not told", lang)
		}
	}
}

// TestInvoicePaidBeforeAWithdrawalIsListed covers a bank transfer, whose refund the
// portal cannot see.
func TestInvoicePaidBeforeAWithdrawalIsListed(t *testing.T) {
	b, _ := withdrawnPaidEarlyStart(t)
	triageSignIn(t, b, "invoice-refund-operator", "operator-workspace", "operator")
	page := operatorInbox(t, b, "en")
	if !strings.Contains(page, "refund the rest by bank transfer, with a credit note in Numina, by ") || !strings.Contains(page, "The portal cannot see this refund, so the line stays for 60 days.") {
		t.Error("the operator is not told to refund a paid invoice")
	}
	fixtureExec(t, migrationDB(t), `UPDATE portal_order_withdrawals SET withdrawn_at=withdrawn_at-interval '61 days'`)
	fixtureExec(t, migrationDB(t), `UPDATE portal_order_charges SET settled_at=settled_at-interval '61 days'`)
	if strings.Contains(operatorInbox(t, b, "en"), "payment-attention") {
		t.Error("the line never ends")
	}
}

// TestRefundOfARenewalAfterTheWithdrawalIsAccepted: that renewal never funds a
// month, so its refund must not fail until Stripe stops trying.
func TestRefundOfARenewalAfterTheWithdrawalIsAccepted(t *testing.T) {
	b, fake := subscribedCardOrder(t)
	withdraw(t, b)
	fake.mu.Lock()
	fake.intents = map[string]string{"pi_after": "in_after"}
	fake.invoices = map[string]map[string]any{"in_after": {"id": "in_after", "created": time.Now().AddDate(0, 2, 0).Unix(), "parent": map[string]any{"subscription_details": map[string]any{"subscription": "sub_1", "metadata": map[string]any{"portal_order": orderID(t, b)}}}}}
	fake.mu.Unlock()
	mustSend(t, b, "evt_after_refund", "charge.refunded", map[string]any{"id": "ch_after", "payment_intent": "pi_after", "amount": 12500, "amount_refunded": 12500})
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

// TestReverseChargeNoteAsksWhoseNumberItIs: anyone can type another company's valid
// VAT number and get the price without VAT, so the operator compares before work starts.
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

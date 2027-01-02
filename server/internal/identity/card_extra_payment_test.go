package identity

import (
	"strings"
	"testing"
)

// A payment can still reach a replaced session, as in
// TestPrivateCardRetriesKeepEverySession. Count a second session's actual
// payment separately from repeated notifications of the first payment.
func TestPrivateCardExtraPaymentIsReturned(t *testing.T) {
	b, fake := cardOrderFixture(t, 375000, 0)
	placeCardOrder(t, b)
	mustSend(t, b, "evt_fail", "checkout.session.async_payment_failed", map[string]any{"id": "cs_test_1", "mode": "payment", "payment_status": "unpaid"})
	retry := cardCheckoutRetryForm(t, receipt(t, b, "en"))
	if code, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/orders", retry, b.site.URL); code != 303 {
		t.Fatalf("checkout retry returned %d", code)
	}
	first := paidSession(375000, "dkk")
	mustSend(t, b, "evt_paid", "checkout.session.completed", first)
	mustSend(t, b, "evt_repeat", "checkout.session.completed", first)
	second := paidSession(375000, "dkk")
	second["id"] = "cs_test_2"
	mustSend(t, b, "evt_second", "checkout.session.completed", second)
	mustSend(t, b, "evt_again", "checkout.session.completed", second)
	customer := b.client
	triageSignIn(t, b, "extra-operator", "operator-workspace", "operator")
	page := operatorInbox(t, b, "en")
	if strings.Count(page, "refund 3,750 DKK.") != 1 || !strings.Contains(page, "<code>cs_test_2</code>") || strings.Contains(page, "can then pay again") {
		t.Fatal("only the second payment should be listed for a refund")
	}
	fake.mu.Lock()
	fake.intents["pi_second"] = "cs_test_2"
	fake.mu.Unlock()
	mustSend(t, b, "evt_return", "charge.refunded", map[string]any{"id": "ch_second", "payment_intent": "pi_second", "amount_refunded": 375000})
	if strings.Contains(operatorInbox(t, b, "en"), "payment-attention") {
		t.Error("the operator is still asked for a refund")
	}
	b.client = customer
	if page := receipt(t, b, "en"); !strings.Contains(page, "Accepted proposal: 3,750 DKK — paid") || strings.Contains(page, "Start card payment") {
		t.Error("refunding the second payment reopened the paid order")
	}
}

func TestPrivateCardExtraRenewalIsReturned(t *testing.T) {
	b, fake := subscribedCardOrder(t)
	invoice := paidRenewal(t, b, fake, nextMonth(), 12500)
	mustSend(t, b, "evt_paid", "invoice.paid", invoice)
	mustSend(t, b, "evt_repeat", "invoice.paid", invoice)
	invoice["id"] = "in_extra"
	mustSend(t, b, "evt_extra", "invoice.paid", invoice)
	triageSignIn(t, b, "extra-operator", "operator-workspace", "operator")
	page := operatorInbox(t, b, "en")
	if strings.Count(page, "refund 125 DKK.") != 1 || !strings.Contains(page, "<code>in_extra</code>") || strings.Contains(page, "is still missing") {
		t.Error("the month is paid and only the extra renewal should be returned")
	}
}

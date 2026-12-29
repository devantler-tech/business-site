package identity

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestOperatorSeesWhenThePortalRecordedADelayedPayment(t *testing.T) {
	b, _ := cardOrderFixture(t, 375000, 0)
	placeCardOrder(t, b)
	// The customer already paid when they withdrew, but Stripe's message arrived later.
	paid, at := paidSession(375000, "dkk"), time.Now()
	withdraw(t, b)
	if status := sendEventAt(t, b, "/portal/stripe/webhook", "evt_delayed", "checkout.session.completed", paid, webhookSecret, at); status != http.StatusOK {
		t.Fatalf("the delayed payment returned %d", status)
	}
	triageSignIn(t, b, "payment-operator", "operator-workspace", "operator")
	for lang, claim := range map[string]string{"en": "The customer paid after", "da": "Kunden betalte efter"} {
		detail := mustPage(t, b, "/portal/operator/requests/"+proposalRequestID+"?lang="+lang)
		if strings.Contains(detail, claim) || strings.Contains(operatorInbox(t, b, lang), claim) {
			t.Errorf("%s: the time of the report is given as the time of payment", lang)
		}
	}
}

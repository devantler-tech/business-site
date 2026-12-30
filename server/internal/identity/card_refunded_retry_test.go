package identity

import (
	"strings"
	"testing"
)

func TestPrivateCardReturnedMismatchStillAllowsRetry(t *testing.T) {
	b, fake := cardOrderFixture(t, 375000, 0)
	placeCardOrder(t, b)
	wrong := paidSession(370000, "dkk")
	mustSend(t, b, "evt_paid", "checkout.session.completed", wrong)
	refundSession(t, b, fake, "evt_returned", 370000, 370000)
	if !strings.Contains(receipt(t, b, "en"), "Start card payment") {
		t.Fatal("a full refund should allow a new checkout")
	}
	// A second event about that payment can arrive after the refund.
	mustSend(t, b, "evt_late", "checkout.session.completed", wrong)
	form := cardCheckoutRetryForm(t, receipt(t, b, "en"))
	if code, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/orders", form, b.site.URL); code != 303 || len(fake.sessions()) != 2 {
		t.Fatalf("the customer could not pay the right amount: %d", code)
	}
}

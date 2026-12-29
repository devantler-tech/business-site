package identity

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestOperatorDoesNotInvoiceAHeldChargeWhenNothingIsOwed(t *testing.T) {
	for _, early := range []bool{false, true} {
		b, fake, cfg := danishOrderFixture(t)
		if !early {
			fixtureExec(t, migrationDB(t), `UPDATE portal_orders SET early_start_at=NULL`)
		}
		heldForAWrongTotal(t, b, fake, cfg)
		client := b.client
		operator, _, _ := operatorOrderForm(t, b, "invoice-operator")
		check := func(withdrawn bool) {
			t.Helper()
			for lang, words := range map[string][2]string{
				"en": {"invoice by hand in Numina", "nothing to pay"},
				"da": {"fakturér manuelt i Numina", "intet at betale"},
			} {
				page := mustPage(t, b, "/portal/operator/requests/"+proposalRequestID+"?lang="+lang)
				if !strings.Contains(page, `data-charge-state="held"`) || strings.Contains(page, words[0]) == withdrawn || strings.Contains(page, words[1]) != withdrawn {
					t.Errorf("%s early start=%t withdrawn=%t: wrong instruction for the held charge", lang, early, withdrawn)
				}
			}
		}
		check(false)
		b.client = client
		withdraw(t, b)
		b.client = operator
		if early {
			page := mustPage(t, b, "/portal/operator/requests/"+proposalRequestID+"?lang=en")
			form := workNativeForm(t, page, "requests/"+proposalRequestID+"/withdrawal-settlement")
			form.Set("owed_dkk", "0")
			if status, _, _ := b.request(http.MethodPost, settlementPath, form, b.site.URL); status != http.StatusSeeOther {
				t.Fatalf("the zero settlement returned %d", status)
			}
		}
		check(true)
	}
}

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

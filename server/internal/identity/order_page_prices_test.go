// cspell:words Månedsbeløb
package identity

import (
	"net/http"
	"strings"
	"testing"
)

func TestNewMonthlyPaymentLinkOmitsEndedAddon(t *testing.T) {
	b, stripe := emailCardOrder(t)
	if !strings.Contains(orderPageText(t, b, "lang=en"), "Monthly amount · 400 DKK") {
		t.Fatal("original payment link lacks the email add-on")
	}
	end, _ := addonEndForm(t, b, "email")
	if status, _, _ := b.request(http.MethodPost, invoicePacePath+"/addon-end", end, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("ending email returned %d", status)
	}
	session := map[string]any{"id": "cs_test_2", "mode": "subscription"}
	if sendEvent(t, b, "evt_expired", "checkout.session.expired", session, webhookSecret) != http.StatusOK {
		t.Fatal("subscription session expiry refused")
	}
	retry := workNativeForm(t, orderPageText(t, b, "lang=en"), "orders")
	if status, _, _ := b.request(http.MethodPost, invoicePacePath+"/orders", retry, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("requesting a new payment link returned %d", status)
	}
	sessions := stripe.sessions()
	if len(sessions) != 3 || sessions[2].Get("mode") != "subscription" ||
		sessions[2].Get("line_items[0][price_data][unit_amount]") != "30000" || sessions[2].Has("line_items[1][quantity]") {
		t.Fatal("expected a replacement subscription for hosting alone")
	}
	for lang, label := range map[string]string{"en": "Monthly amount", "da": "Månedsbeløb"} {
		if !strings.Contains(orderPageText(t, b, "lang="+lang), label+" · 300 DKK") {
			t.Errorf("%s payment link does not show the 300 DKK sent to Stripe", lang)
		}
	}
}

func TestSharedOfferShowsPaceOnlyInDenmark(t *testing.T) {
	b := acceptanceFixture(t)
	confirmationFixture(t, b)
	cardBillingFixture(t, b)
	_, billing := newFakeNumina(t)
	b.svc.LinkBillingContactReader(billing.Numina)
	if err := b.svc.EnableEUSales(&fixtureVATRegister{}); err != nil {
		t.Fatal(err)
	}
	euFlags(t, b, true)
	mustSaveBilling(t, b, nil)
	if !strings.Contains(orderPageText(t, b, "lang=en"), "Slow Pace:") {
		t.Fatal("the Danish offer lacks Pace before acceptance")
	}
	mustSaveBilling(t, b, germanPrivate)
	for _, lang := range []string{"en", "da"} {
		page := orderPageText(t, b, "lang="+lang)
		if !strings.Contains(page, (orderAddon{ID: "statistics"}).Title(lang)+":") {
			t.Errorf("%s offer lacks ordinary add-ons", lang)
		}
		if strings.Contains(page, " Pace:") {
			t.Errorf("%s offer lists Pace outside Denmark", lang)
		}
	}
}

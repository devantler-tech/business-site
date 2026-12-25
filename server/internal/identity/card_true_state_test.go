// cspell:words Projekter fakturaland vurdering bestille midlertidigt utilgængelig fakturaoplysninger oplyst Vurder blive
package identity

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/numina"
)

var outsideEU = url.Values{"country": {"other"}, "cvr": {""}, "company": {""}}

var assessmentNotice = map[string]string{
	"en": "Projects in your billing country need a separate assessment before you can order. Write to ned@devantler.tech, and we will find out what is possible.",
	"da": "Projekter i dit fakturaland kræver en særskilt vurdering, før du kan bestille. Skriv til ned@devantler.tech, så finder vi ud af, hvad der kan lade sig gøre.",
}

// TestCardOutsideEUWaitsForAssessment covers both ways to pay: the page promises an
// assessment first, so neither may take an order at the Danish price.
func TestCardOutsideEUWaitsForAssessment(t *testing.T) {
	for _, eu := range []bool{true, false} {
		for _, lang := range []string{"en", "da"} {
			t.Run(lang, func(t *testing.T) {
				b, stripe, provider, _ := euOrderFixture(t)
				mustSaveBilling(t, b, nil)
				form, _ := euOrderForm(t, b, lang)
				euFlags(t, b, eu)
				mustSaveBilling(t, b, outsideEU)

				page := receipt(t, b, lang)
				if !strings.Contains(page, assessmentNotice[lang]) {
					t.Error("the order page does not say that the project needs an assessment")
				}
				for _, wrong := range []string{
					`name="collection"`, "Order with obligation to pay", "Bestil med betalingspligt",
					"complete and confirmed billing details", "er udfyldt og bekræftet", "You can pay by invoice", "Du kan betale med faktura",
					"temporarily unavailable", "midlertidigt utilgængelig",
				} {
					if strings.Contains(page, wrong) {
						t.Errorf("the order page still says %q", wrong)
					}
				}
				for _, collection := range []string{"invoice", "card"} {
					form.Set("collection", collection)
					status, _, headers := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/orders", form, b.site.URL)
					if status != http.StatusSeeOther || !strings.Contains(headers.Get("Location"), "vat=changed") {
						t.Errorf("the %s order returned %d to %q", collection, status, headers.Get("Location"))
					}
				}
				assertNoOrderIntakeEffects(t, b)
				if len(stripe.sessions()) != 0 || provider.contactCreates != 0 {
					t.Error("a refused order reached Stripe or Numina")
				}
				if page = mustPage(t, b, "/portal/requests/"+proposalRequestID+"?lang="+lang+"&vat=changed"); !strings.Contains(page, assessmentNotice[lang]) {
					t.Error("a refused customer is not told why")
				}

				// Correcting the country opens ordering again.
				mustSaveBilling(t, b, nil)
				if page = receipt(t, b, lang); strings.Contains(page, assessmentNotice[lang]) || !strings.Contains(page, `name="collection"`) {
					t.Error("a Danish customer still cannot order")
				}
			})
		}
	}
}

// TestCardOutsideEUKeepsAPlacedOrder covers a customer who moves after ordering.
func TestCardOutsideEUKeepsAPlacedOrder(t *testing.T) {
	b, _, _, _ := euOrderFixture(t)
	mustSaveBilling(t, b, nil)
	form, _ := euOrderForm(t, b, "en")
	form.Set("collection", "invoice")
	for range 2 {
		if status, _, headers := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/orders", form, b.site.URL); status != http.StatusSeeOther || strings.Contains(headers.Get("Location"), "vat=changed") {
			t.Fatalf("the order or its retry returned %d to %q", status, headers.Get("Location"))
		}
		mustSaveBilling(t, b, outsideEU)
	}
	if page := receipt(t, b, "en"); !strings.Contains(page, "Order recorded") || strings.Contains(page, assessmentNotice["en"]) {
		t.Error("a placed order is shown as waiting for an assessment")
	}
}

// TestCardNoticeAsksOnlyForMissingDetails covers complete details that Numina cannot confirm.
func TestCardNoticeAsksOnlyForMissingDetails(t *testing.T) {
	b, _, provider, _ := euOrderFixture(t)
	asks := map[string]string{"en": "Card payment requires complete and confirmed billing details.", "da": "Kortbetaling kræver, at dine fakturaoplysninger er udfyldt og bekræftet."}
	held := map[string]string{"en": "Card payment is not available for your details right now. Write to ned@devantler.tech if you want to pay by card.", "da": "Kortbetaling er ikke tilgængelig med dine oplysninger lige nu. Skriv til ned@devantler.tech, hvis du vil betale med kort."}
	for lang, notice := range asks {
		if !strings.Contains(receipt(t, b, lang), notice) {
			t.Errorf("%s: missing details are not asked for", lang)
		}
	}
	mustSaveBilling(t, b, nil)
	provider.contacts["other"] = numina.Contact{ID: "other", Name: "Same Company", Email: "other@example.invalid", CVR: 12345678}
	for lang, notice := range held {
		page := receipt(t, b, lang)
		if strings.Contains(page, asks[lang]) || !strings.Contains(page, notice) {
			t.Errorf("%s: complete details are asked for again, or the customer has no way forward", lang)
		}
		if !strings.Contains(page, `name="collection" value="invoice"`) {
			t.Errorf("%s: invoice payment is gone", lang)
		}
	}
}

// TestCardOperatorSeesTheCustomersCountry covers the page where an offer is shared.
func TestCardOperatorSeesTheCustomersCountry(t *testing.T) {
	b, _, _, _ := euOrderFixture(t)
	customer := b.client
	triageSignIn(t, b, "country-operator", "operator-workspace", "operator")
	operator := b.client
	for _, trial := range []struct {
		billing url.Values
		en, da  string
	}{
		{nil, "Customer’s billing country: Not given yet", "Kundens fakturaland: Ikke oplyst endnu"},
		{url.Values{}, "Customer’s billing country: Denmark", "Kundens fakturaland: Danmark"},
		{germanPrivate, "Customer’s billing country: Germany", "Kundens fakturaland: Tyskland"},
		{outsideEU, "Customer’s billing country: Outside Denmark and the EU. Assess the project before you share an offer.", "Kundens fakturaland: Uden for Danmark og EU. Vurder projektet, før du deler et tilbud."},
	} {
		if trial.billing != nil {
			b.client = customer
			mustSaveBilling(t, b, trial.billing)
		}
		b.client = operator
		for lang, want := range map[string]string{"en": trial.en, "da": trial.da} {
			if page := mustPage(t, b, "/portal/operator/requests/"+proposalRequestID+"?lang="+lang); !strings.Contains(page, want) {
				t.Errorf("the operator does not see %q", want)
			}
		}
	}
}

// TestCardReturnSaysThePaymentIsBeingConfirmed covers the time between Stripe's return
// address and its signed event. The address is a hint for the text, never proof.
func TestCardReturnSaysThePaymentIsBeingConfirmed(t *testing.T) {
	b, stripe := cardOrderFixture(t, 375000, 12500)
	placeCardOrder(t, b)
	sessions := stripe.sessions()
	if len(sessions) != 2 {
		t.Fatalf("%d checkouts", len(sessions))
	}
	confirming := map[string]string{"en": "Your payment is being confirmed.", "da": "Din betaling er ved at blive bekræftet."}
	for _, session := range sessions {
		success, err := url.Parse(session.Get("success_url"))
		if err != nil {
			t.Fatal(err)
		}
		cancel, err := url.Parse(session.Get("cancel_url"))
		if err != nil {
			t.Fatal(err)
		}
		if success.Query().Get("paid") == "" || cancel.Query().Has("paid") {
			t.Fatalf("the return addresses are the same: %s and %s", success, cancel)
		}
		for lang, notice := range confirming {
			back, away := success.Query(), cancel.Query()
			back.Set("lang", lang)
			away.Set("lang", lang)
			page := mustPage(t, b, "/portal/requests/"+proposalRequestID+"?"+back.Encode())
			if strings.Count(page, notice) != 1 {
				t.Errorf("%s: a customer who has paid is not told that the payment is being confirmed", lang)
			}
			if strings.Count(page, `class="checkout-link"`) != 2 {
				t.Errorf("%s: a payment that was not finished can no longer be opened", lang)
			}
			if page = mustPage(t, b, "/portal/requests/"+proposalRequestID+"?"+away.Encode()); strings.Contains(page, notice) || strings.Count(page, `class="checkout-link"`) != 2 {
				t.Errorf("%s: a customer who cancelled is not offered the payment again", lang)
			}
		}
	}
	for _, query := range []string{"&paid=other", "&paid="} {
		if page := mustPage(t, b, "/portal/requests/"+proposalRequestID+"?lang=en"+query); strings.Contains(page, confirming["en"]) {
			t.Errorf("%q is taken for a payment", query)
		}
	}
	if states := chargeStates(t, b); slices.Contains([]string{states["acceptance"]}, "settled") {
		t.Error("the return address funded the order")
	}
}

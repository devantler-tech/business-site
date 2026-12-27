// cspell:words Projekter fakturaland vurdering bestille bestilles bekræftelse betalingsudbyderen midlertidigt utilgængelig Betalingslinket linket tilgængeligt løsning fakturaoplysninger oplyst Vurder blive
package identity

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/numina"
)

var outsideEU = url.Values{"country": {"other"}, "cvr": {""}, "company": {""}}

// outsideEUOnly is the least such a customer can save: the form asks for no address.
var outsideEUOnly = url.Values{"country": {"other"}, "cvr": {""}, "company": {""}, "street": {""}, "zip": {""}, "city": {""}}

var assessmentNotice = map[string]string{
	"en": "Projects in your billing country need a separate assessment and cannot be ordered here. Write to ned@devantler.tech, and we will find out what is possible.",
	"da": "Projekter i dit fakturaland kræver en særskilt vurdering og kan ikke bestilles her. Skriv til ned@devantler.tech, så finder vi ud af, hvad der kan lade sig gøre.",
}

// TestCardOutsideEUWaitsForAssessment covers both ways to pay: the page promises an
// assessment first, so neither may take an order at the Danish price.
func TestCardOutsideEUWaitsForAssessment(t *testing.T) {
	for _, eu := range []bool{true, false} {
		for lang, billing := range map[string]url.Values{"en": outsideEU, "da": outsideEUOnly} {
			t.Run(fmt.Sprintf("EU sales %t, %s", eu, lang), func(t *testing.T) {
				b, stripe, provider, _ := euOrderFixture(t)
				mustSaveBilling(t, b, nil)
				form, _ := euOrderForm(t, b, lang)
				euFlags(t, b, eu)
				mustSaveBilling(t, b, billing)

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
	asks := map[string]string{"en": "Before you can order, add your country and address.", "da": "Udfyld land og adresse, før du kan bestille."}
	held := map[string]string{"en": "Card payment is not available for your details right now. Write to ned@devantler.tech if you want to pay by card.", "da": "Kortbetaling er ikke tilgængelig med dine oplysninger lige nu. Skriv til ned@devantler.tech, hvis du vil betale med kort."}
	fixtureExec(t, b.pool, `UPDATE portal_contacts SET billing_country='',street='',zip='',city=''`)
	for lang, notice := range asks {
		if !strings.Contains(receipt(t, b, lang), notice) {
			t.Errorf("%s: missing details are not asked for", lang)
		}
	}
	mustSaveBilling(t, b, nil)
	provider.contacts["other"] = numina.Contact{ID: "other", Name: "Same Company", Email: "other@example.invalid", CVR: 12345678}
	for lang, notice := range held {
		page := html.UnescapeString(receipt(t, b, lang))
		if strings.Contains(page, asks[lang]) || strings.Contains(page, "complete and confirmed billing details") || strings.Contains(page, "er udfyldt og bekræftet") || !strings.Contains(page, notice) {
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
	fixtureExec(t, b.pool, `DELETE FROM portal_contacts`)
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
	confirming := map[string]map[string]string{
		"one-time": {"en": "If you have just paid, we are waiting for confirmation", "da": "Hvis du lige har betalt, venter vi på bekræftelse"},
		"monthly":  {"en": "If you have just set up monthly payments, we are waiting for confirmation", "da": "Hvis du lige har oprettet den månedlige betaling, venter vi på bekræftelse"},
	}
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
		for lang, notice := range confirming[success.Query().Get("paid")] {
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
		if page := mustPage(t, b, "/portal/requests/"+proposalRequestID+"?lang=en"+query); strings.Contains(page, "waiting for confirmation") {
			t.Errorf("%q is taken for a payment", query)
		}
	}
	if states := chargeStates(t, b); states["acceptance"] == "settled" {
		t.Error("the return address funded the order")
	}
}

// TestCardReturnIsShownWhileTheLinkIsHidden covers a customer who comes back from paying
// while the country cannot be confirmed: the link is hidden, but not the news.
func TestCardReturnIsShownWhileTheLinkIsHidden(t *testing.T) {
	b, provider := openDanishCardOrder(t)
	clear(provider.contacts)
	for lang, want := range map[string][2]string{
		"en": {"If you have just paid, we are waiting for confirmation", "The link for your other payment is not available right now. Try again later"},
		"da": {"Hvis du lige har betalt, venter vi på bekræftelse", "Linket til din anden betaling er ikke tilgængeligt lige nu. Prøv igen senere"},
	} {
		page := mustPage(t, b, "/portal/requests/"+proposalRequestID+"?paid=one-time&lang="+lang)
		if !strings.Contains(page, want[0]) || !strings.Contains(page, want[1]) || strings.Contains(page, `class="checkout-link"`) {
			t.Errorf("%s: the payment is not mentioned, complete details are asked for, or the link is open", lang)
		}
		if other := map[string]string{"en": "da", "da": "en"}[lang]; !strings.Contains(html.UnescapeString(page), "?lang="+other+"&paid=one-time") {
			t.Errorf("%s: the news is lost when the language changes", lang)
		}
	}
	// An operator can link a customer who has saved no billing details.
	fixtureExec(t, b.pool, `UPDATE portal_contacts SET billing_country='',cvr='',street='',zip='',city=''`)
	if page := mustPage(t, b, "/portal/requests/"+proposalRequestID+"?paid=one-time&lang=en"); !strings.Contains(page, "The link for your other payment is not available right now") {
		t.Error("a linked Danish customer is asked for billing details that would not help")
	}
}

// TestCardNoticeWhenEUSalesAreOff covers complete details in a country that cannot order now.
func TestCardNoticeWhenEUSalesAreOff(t *testing.T) {
	b, _, _, _ := euOrderFixture(t)
	mustSaveBilling(t, b, germanPrivate)
	euFlags(t, b, false)
	for lang, want := range map[string]string{"en": "You cannot order here right now. Write to ned@devantler.tech and we will find a solution. <a href", "da": "Du kan ikke bestille her lige nu. Skriv til ned@devantler.tech, så finder vi en løsning. <a href"} {
		page := html.UnescapeString(receipt(t, b, lang))
		if !strings.Contains(page, want) || strings.Contains(page, "Add or check your billing details") || strings.Contains(page, "Udfyld eller kontrollér") {
			t.Errorf("%s: complete details are asked for again", lang)
		}
	}
}

// TestCardOfferReviewWaitsForAssessment covers the page before the offer is accepted.
func TestCardOfferReviewWaitsForAssessment(t *testing.T) {
	b := acceptanceFixture(t)
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing"), []any{true, true, true, true, true, true, true})
	mustSaveBilling(t, b, outsideEU)
	for lang, notice := range assessmentNotice {
		path := "/portal/requests/" + proposalRequestID
		form := workNativeForm(t, mustPage(t, b, path+"?lang="+lang), "proposal-review")
		status, page, _ := b.request(http.MethodPost, path+"/proposal-review", form, b.site.URL)
		if status != http.StatusOK || !strings.Contains(page, notice) || strings.Contains(page, "You can pay by invoice") || strings.Contains(html.UnescapeString(page), "Du kan betale med faktura") {
			t.Errorf("%s: the offer can be ordered before the assessment", lang)
		}
	}
}

// TestSaleVATMatchesOnlyTheCountryItWasDecidedFrom covers details saved during an order.
func TestSaleVATMatchesOnlyTheCountryItWasDecidedFrom(t *testing.T) {
	danish := saleVAT{Treatment: vatDanish}
	for country, want := range map[string]bool{"": true, countryDenmark: true, countryOther: false, "DE": false} {
		if danish.matches(country, "") != want {
			t.Errorf("a Danish sale matches %q: %t", country, !want)
		}
	}
}

// TestCardCustomerCountryIsForOperators covers a customer, who may not read it this way.
func TestCardCustomerCountryIsForOperators(t *testing.T) {
	b := acceptanceFixture(t)
	customer := authenticateExistingMember(t, b, "consent-client")
	if country, err := b.svc.readRequestCountry(t.Context(), customer, proposalRequestID, "en"); err == nil || country != "" {
		t.Errorf("a customer read %q", country)
	}
	operator := authenticateExistingMember(t, b, "proposal-operator")
	if country, err := b.svc.readRequestCountry(t.Context(), operator, proposalRequestID, "en"); err != nil || country != "Not given yet" {
		t.Errorf("the operator read %q: %v", country, err)
	}
}

// TestCardReturnFromTheOnlyPaymentHasOneMessage covers the same moment without a second
// payment: "try again later" would read as if the payment had failed.
func TestCardReturnFromTheOnlyPaymentHasOneMessage(t *testing.T) {
	b, _ := cardOrderFixture(t, 375000, 0)
	placeCardOrder(t, b)
	b.svc.LinkBillingContactReader(fixtureBillingContact{country: "SE"})
	path := "/portal/requests/" + proposalRequestID + "?lang=en"
	page := mustPage(t, b, path+"&paid=one-time")
	if !strings.Contains(page, "If you have just paid, we are waiting for confirmation") || strings.Contains(page, `class="checkout-link"`) {
		t.Error("the payment is not mentioned, or the link is open")
	}
	for _, doubt := range []string{"Try again later", "Card payment requires"} {
		if strings.Contains(page, doubt) {
			t.Errorf("a customer who has just paid also reads %q", doubt)
		}
	}
	if page = mustPage(t, b, path); !strings.Contains(page, "Card payment requires") && !strings.Contains(page, "The payment link is not available right now.") {
		t.Error("a hidden link is not explained")
	}
}

// TestOrderPageSeparatesTheOrderDateFromTheWithdrawalDeadline keeps the time of the
// client's request to begin early apart from the deadline it names: beside each
// other they read as if the right to withdraw ended when the order was placed.
// After a withdrawal, an invoice sent before it no longer simply awaits payment.
func TestOrderPageSeparatesTheOrderDateFromTheWithdrawalDeadline(t *testing.T) {
	b, _, cfg := danishOrderFixture(t)
	bookedAfterSync(t, b, cfg)
	var asked time.Time
	if err := b.pool.QueryRow(t.Context(), `SELECT early_start_at FROM portal_orders`).Scan(&asked); err != nil {
		t.Fatal(err)
	}
	words := map[string][6]string{
		"da": {"Du bad den ", " om, at arbejdet begynder med det samme, inden fortrydelsesfristen udløber.", "udløb (", "faktureret, afventer betaling", "faktureret, før du fortrød. Beløbet beregnes efter din fortrydelse", "Beløbet beregnes"},
		"en": {"On ", " you asked for work to begin right away, before the withdrawal period ends.", "period (", "invoiced, awaiting payment", "invoiced before you withdrew. The amount is being settled after your withdrawal", "The amount is being settled"},
	}
	for lang, w := range words {
		page := html.UnescapeString(receipt(t, b, lang))
		if _, rest, found := strings.Cut(page, w[0]+"<time "); !found || !strings.Contains(rest, danishTime(asked, lang)+"</time>"+w[1]) || strings.Contains(page, w[2]) {
			t.Errorf("%s: the order date is still beside the withdrawal deadline", lang)
		}
		if !strings.Contains(page, w[3]) || strings.Contains(page, w[4]) {
			t.Errorf("%s: an unpaid invoice does not await payment", lang)
		}
	}
	withdraw(t, b)
	for lang, w := range words {
		if page := receipt(t, b, lang); strings.Contains(page, w[3]) || !strings.Contains(page, w[4]) {
			t.Errorf("%s: a withdrawn order still asks for its invoice to be paid", lang)
		}
	}
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_withdrawal_settlements(order_id,owed_minor,operator_issuer,operator_subject) SELECT order_id,100000,'fixture','operator' FROM portal_order_withdrawals`)
	for lang, w := range words {
		page := html.UnescapeString(receipt(t, b, lang))
		if only := map[string]string{"da": "Du skal ikke betale den, men kun beløbet for det udførte arbejde.", "en": "Do not pay it, only the amount for the work done."}[lang]; !strings.Contains(page, only) {
			t.Errorf("%s: the customer is not told which amount to pay", lang)
		}
		if strings.Contains(page, w[5]) || !strings.Contains(page, strings.SplitN(w[4], ".", 2)[0]) || !strings.Contains(page, dkk(lang, 1000)) {
			t.Errorf("%s: the amount is still being settled after it was recorded", lang)
		}
	}
	fixtureExec(t, migrationDB(t), `UPDATE portal_withdrawal_settlements SET owed_minor=0`)
	for lang, want := range map[string]string{"da": "Den skal du ikke betale.", "en": "You do not need to pay it."} {
		if !strings.Contains(html.UnescapeString(receipt(t, b, lang)), want) {
			t.Errorf("%s: an amount of zero is asked for", lang)
		}
	}
}

// TestWithdrawnOrderIsNotBeingInvoiced covers charges that were never invoiced:
// nothing is, after a withdrawal.
func TestWithdrawnOrderIsNotBeingInvoiced(t *testing.T) {
	words := map[string][3]string{
		"da": {"under forberedelse", "ikke faktureret, før du fortrød", "Den skal du ikke betale"},
		"en": {"being prepared", "not invoiced before you withdrew", "You do not need to pay it"},
	}
	for _, state := range []string{"pending", "held"} {
		b, _, _ := danishOrderFixture(t)
		fixtureExec(t, migrationDB(t), `INSERT INTO portal_order_charges(order_id,period,identity,gross_minor,net_minor,vat_minor,state)
 SELECT id,'acceptance','portal-'||id||'-acceptance',125000,100000,25000,$1 FROM portal_orders`, state)
		for lang, w := range words {
			if page := html.UnescapeString(receipt(t, b, lang)); !strings.Contains(page, w[0]) || strings.Contains(page, w[1]) {
				t.Errorf("%s %s: an order in progress is not being prepared", lang, state)
			}
		}
		withdraw(t, b)
		for lang, w := range words {
			if page := html.UnescapeString(receipt(t, b, lang)); strings.Contains(page, w[0]) || !strings.Contains(page, w[1]) {
				t.Errorf("%s %s: a withdrawn order is still being prepared", lang, state)
			}
		}
	}
	b, _, cfg := danishOrderFixture(t)
	bookedAfterSync(t, b, cfg)
	fixtureExec(t, migrationDB(t), `UPDATE portal_orders SET early_start_at=NULL`)
	withdraw(t, b)
	for lang, w := range words {
		if page := html.UnescapeString(receipt(t, b, lang)); !strings.Contains(page, w[2]) {
			t.Errorf("%s: the customer is not told that the invoice need not be paid", lang)
		}
	}
}

// TestCardPaymentAfterTheBillingDetailsChanged covers an open payment for an order
// that no longer matches the saved details: the customer can correct them or write.
func TestCardPaymentAfterTheBillingDetailsChanged(t *testing.T) {
	b, _ := openDanishCardOrder(t)
	mustSaveBilling(t, b, germanPrivate)
	for lang, want := range map[string][2]string{
		"en": {"The payment link requires your billing details to match the order.", "The link for your other payment requires your billing details to match the order."},
		"da": {"Betalingslinket kræver, at dine fakturaoplysninger passer til ordren.", "Linket til din anden betaling kræver, at dine fakturaoplysninger passer til ordren."},
	} {
		for i, query := range []string{"", "paid=one-time&"} {
			page := html.UnescapeString(mustPage(t, b, "/portal/requests/"+proposalRequestID+"?"+query+"lang="+lang))
			_, rest, found := strings.Cut(page, want[i])
			if !found || !strings.Contains(rest[:300], `/contact?checkout=`+proposalRequestID+`&lang=`+lang) || !strings.Contains(rest[:300], "ned@devantler.tech") {
				t.Errorf("%s %q: the customer has no way forward", lang, query)
			}
		}
	}
}

// TestOutsideEUOfferWithoutAScheduleCannotBeOrdered covers a customer outside the EU
// whose accepted offer also lacks its processing agreement: two holds never add up to an order form.
func TestOutsideEUOfferWithoutAScheduleCannotBeOrdered(t *testing.T) {
	b := acceptHostingOfferWithoutSchedule(t)
	fixtureExec(t, b.pool, `UPDATE portal_contacts SET billing_country='other',cvr='',street='',zip='',city=''`)
	for _, lang := range []string{"en", "da"} {
		page := orderPageText(t, b, "lang="+lang)
		if strings.Contains(page, `name="terms_hash"`) || strings.Contains(page, `name="collection"`) {
			t.Errorf("%s: the order form is offered", lang)
		}
		if !strings.Contains(page, `href="mailto:ned@devantler.tech"`) {
			t.Errorf("%s: the customer has no way forward", lang)
		}
	}
}

// openDanishCardOrder places a Danish card order whose two payments are still open.
func openDanishCardOrder(t *testing.T) (*browserFixture, *fakeNumina) {
	t.Helper()
	b, stripe, provider, _ := euOrderFixture(t)
	mustSaveBilling(t, b, nil)
	form, _ := euOrderForm(t, b, "en")
	form.Set("collection", "card")
	if status := postCardOrder(t, b, form); status != http.StatusSeeOther || len(stripe.sessions()) != 2 {
		t.Fatalf("the card order returned %d with %d checkouts", status, len(stripe.sessions()))
	}
	return b, provider
}

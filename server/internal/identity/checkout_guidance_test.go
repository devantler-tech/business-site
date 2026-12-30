package identity

// cspell:words midlertidigt utilgængelig

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func TestCheckoutDisclosesAvailableMethodsBeforeProposalReview(t *testing.T) {
	localized := []struct {
		lang, invoice, card, mobile, monthly, languages, confirmation, ean string
	}{
		{"en", "Invoice (bank transfer)", "Card through Stripe", "Card or MobilePay through Stripe", "monthly amounts by card only", "Danish or English", "download your original confirmation", "before ordering if you need an EAN e-invoice"},
		{"da", "Faktura (bankoverførsel)", "Kort via Stripe", "Kort eller MobilePay via Stripe", "månedlige beløb kun med kort", "dansk eller engelsk", "oprindelige ordrebekræftelse", "inden du bestiller, hvis du skal bruge en EAN-faktura"},
	}
	states := []struct {
		name                         string
		invoice, card, monthly, show bool
		change                       func(*requestPageData)
	}{
		{name: "invoice only", invoice: true, show: true},
		{name: "card only", card: true, show: true},
		{name: "both with hosting", invoice: true, card: true, monthly: true, show: true},
		{name: "monthly card only", card: true, monthly: true, show: true, change: func(p *requestPageData) { p.SharedProposal.OneTimeMinor = 0 }},
		{name: "practice card with hosting", card: true, monthly: true, show: true, change: func(p *requestPageData) { p.ClientPreview = true }},
		{name: "no collection method"},
		{name: "billing disabled", invoice: true, change: func(p *requestPageData) { p.BillingEnabled = false }},
		{name: "agreement unavailable", invoice: true, change: func(p *requestPageData) { p.OrderTerms = nil }},
		{name: "order already placed", invoice: true, change: func(p *requestPageData) { p.Request.Ordered = true }},
		{name: "no price offered", invoice: true, change: func(p *requestPageData) { p.SharedProposal.OneTimeMinor = 0 }},
	}
	for _, l := range localized {
		for _, state := range states {
			t.Run(l.lang+"/"+state.name, func(t *testing.T) {
				page := serviceQuoteClientPage(l.lang)
				proposal := projectProposal{OneTimeMinor: 600000}
				if state.monthly {
					proposal.MonthlyMinor = 30000
				}
				page.View, page.SharedProposal = "receipt", &proposal
				page.AcceptanceEnabled, page.CanAccept, page.BillingEnabled = true, true, true
				page.OrderTerms, page.InvoiceOption, page.CardOption = &orderTermsCopy{Primary: "Fictional agreement"}, state.invoice, state.card
				if state.change != nil {
					state.change(&page)
				}
				doc, body := serviceQuoteRender(t, "requests.html", page)
				if strings.Contains(body, l.ean) != (state.invoice && state.show) {
					t.Error("EAN contact guidance should appear only when invoice ordering is available")
				}
				var guidance *html.Node
				for _, disclosure := range serviceQuoteElements(doc, "details") {
					if serviceQuoteAttr(disclosure, "aria-labelledby") == "before-order" {
						guidance = disclosure
						if serviceQuoteHasAttr(disclosure, "open") {
							t.Error("secondary order guidance should start collapsed")
						}
					}
				}
				if (guidance != nil) != state.show {
					t.Fatal("payment information does not match the proposal's ordering state")
				}
				if !state.show {
					return
				}
				if strings.Contains(body, `id="portal-order"`) {
					t.Error("the offer review entry shows a payment section before there is an order to place")
				}
				oneTime := proposal.OneTimeMinor > 0
				// The accepted payment methods are visible when ordering starts
				// (Consumer Contracts Act, section 11(4)); the steps can stay collapsed.
				var methods *html.Node
				for _, paragraph := range serviceQuoteElements(doc, "p") {
					if serviceQuoteAttr(paragraph, "id") == "accepted-payment-methods" {
						methods = paragraph
					}
				}
				if methods == nil {
					t.Fatal("the accepted payment methods are not shown when ordering starts")
				}
				for parent := methods.Parent; parent != nil; parent = parent.Parent {
					if parent.Type == html.ElementNode && parent.Data == "details" {
						t.Error("the accepted payment methods are hidden in a collapsed section")
					}
				}
				shown, text := serviceQuoteText(methods), serviceQuoteText(guidance)
				for _, want := range []struct {
					text string
					show bool
				}{{l.invoice, state.invoice}, {l.card, state.card && !oneTime}, {l.mobile, state.card && oneTime},
					{l.monthly, state.card && oneTime && state.monthly}} {
					if strings.Contains(shown, want.text) != want.show {
						t.Errorf("unexpected availability of %q", want.text)
					}
				}
				for _, want := range []string{l.languages, l.confirmation} {
					if !strings.Contains(text, want) {
						t.Errorf("the order guidance omits %q", want)
					}
				}
				review := strings.Index(body, `/proposal-review"`)
				if review < 0 {
					t.Fatal("the shared quote has no proposal review action")
				}
				if strings.Index(body, `id="accepted-payment-methods"`) > review {
					t.Error("the accepted payment methods follow the proposal review action")
				}
				if strings.Index(body, `id="before-order"`) > review {
					t.Fatal("the customer sees the order steps after the proposal review action")
				}
			})
		}
	}
}

func TestMonthlyBillingTermsAppearBeforeOrderingAndInTheConfirmation(t *testing.T) {
	for _, wording := range []struct{ lang, lead, last, invoice, card, addon, addonEnd, order string }{
		{"en", "Monthly billing continues until you end it.", "Billing ends after the month in which you end it.", "midnight Copenhagen time", "midnight UTC", "individual monthly add-on", "You can end this add-on on its own on this request.", "Order with obligation to pay"},
		{"da", "Månedlig betaling fortsætter, indtil du opsiger den.", "Betalingen stopper efter den måned, hvor du opsiger.", "midnat dansk tid", "midnat UTC", "enkelt månedligt tilvalg", "Du kan opsige tilvalget for sig her på forespørgslen.", "Bestil med betalingspligt"},
	} {
		for _, tc := range []struct {
			name, collection, addon string
			monthly                 int64
		}{
			{"invoice with monthly add-on", "invoice", "statistics", 9900},
			{"card with hosting", "card", "", 30000},
			{"card one-time", "card", "", 0},
		} {
			t.Run(wording.lang+"/"+tc.name, func(t *testing.T) {
				var b *browserFixture
				if tc.collection == "invoice" {
					b = billingFixture(t)
				} else {
					b, _ = cardOrderFixture(t, 600000, tc.monthly)
				}
				path := "/portal/requests/" + proposalRequestID
				form, page := orderFormFields(t, b, wording.lang)
				form.Set("collection", tc.collection)
				if tc.addon != "" {
					query := url.Values{"lang": {wording.lang}, "addon": {tc.addon}}
					status, summary, _ := b.request(http.MethodGet, path+"?"+query.Encode(), nil, "")
					const addonValue = "statistics:1:75"
					if status != http.StatusOK || !strings.Contains(summary, `name="addon" value="`+addonValue+`"`) {
						t.Fatal("the monthly add-on is missing from the order form")
					}
					page = summary
					form.Add("addon", addonValue)
				}
				periodic := tc.monthly > 0
				notice := strings.Index(page, `id="monthly-billing-terms"`)
				button := strings.Index(page, ">"+wording.order+"</button>")
				if button < 0 || (notice >= 0) != periodic || (periodic && button < notice) {
					t.Fatal("the checkout did not show the recurring billing cutoff before ordering")
				}
				priceTerms := 0
				if periodic {
					priceTerms++
				}
				if tc.addon != "" {
					priceTerms++
				}
				beforeOrder := page[:button]
				if strings.Contains(beforeOrder, wording.lead) || strings.Count(beforeOrder, wording.last) != priceTerms ||
					strings.Count(beforeOrder, `data-monthly-term>`) != priceTerms {
					t.Error("checkout must state duration and cancellation once beside each recurring price")
				}
				if strings.Contains(page, wording.invoice) != periodic || strings.Contains(page, wording.card) != (periodic && tc.collection == "card") {
					t.Error("checkout cutoff guidance does not match the offered methods")
				}
				if strings.Contains(beforeOrder, wording.addonEnd) != (tc.addon != "") {
					t.Error("checkout add-on cancellation guidance does not match the selected add-on")
				}
				confirmation := placeOrderForConfirmation(t, b, path, form)
				if strings.Contains(confirmation, wording.lead) != periodic || strings.Contains(confirmation, wording.last) != periodic ||
					strings.Contains(confirmation, wording.invoice) != (periodic && tc.collection == "invoice") ||
					strings.Contains(confirmation, wording.card) != (periodic && tc.collection == "card") {
					t.Error("the original confirmation did not record the duration and cutoff for its selected payment method")
				}
				if strings.Contains(confirmation, wording.addon) != (tc.addon != "") {
					t.Error("confirmation add-on cancellation guidance does not match the selected add-on")
				}
			})
		}
	}
}

func TestCustomerSeesPaymentGuidanceWhenOrderingIsAvailable(t *testing.T) {
	b := acceptanceFixture(t)
	confirmationFixture(t, b)
	insertFixtureClientContact(t, b)
	path := "/portal/requests/" + proposalRequestID
	billingFlags(t, b, false)
	if status, body, _ := b.request(http.MethodGet, path, nil, ""); status != http.StatusOK || strings.Contains(body, `id="before-order"`) {
		t.Fatal("billing guidance appeared while ordering was disabled")
	}
	billingFlags(t, b, true)
	for _, lang := range []string{"en", "da"} {
		status, body, _ := b.request(http.MethodGet, path+"?lang="+lang, nil, "")
		if status != http.StatusOK || !strings.Contains(body, `id="before-order"`) || strings.Contains(body, "MobilePay") {
			t.Fatalf("%s proposal did not disclose the available invoice path", lang)
		}
	}
	if status, _, _ := b.request(http.MethodPost, path+"/proposal-acceptance", acceptanceForm(t, b), b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("proposal acceptance returned %d", status)
	}
	for _, lang := range []string{"en", "da"} {
		status, body, _ := b.request(http.MethodGet, path+"?lang="+lang, nil, "")
		if status != http.StatusOK || strings.Contains(body, `id="before-order"`) || strings.Contains(body, `class="order-payment-methods"`) ||
			strings.Count(body, `id="ean-invoice-guidance"`) != 1 || !strings.Contains(body, `#contact"`) ||
			!strings.Contains(body, `type="hidden" name="collection" value="invoice"`) || !strings.Contains(body, `href="/portal/contact?checkout=`+proposalRequestID+`&amp;lang=`+lang+`"`) {
			t.Fatalf("%s order did not show the same payment method and contact correction", lang)
		}
	}
}

func TestOrderReviewLinksToContactCorrectionsAndNeedsAnAvailablePaymentMethod(t *testing.T) {
	for _, lang := range []string{"en", "da"} {
		t.Run(lang, func(t *testing.T) {
			page := serviceQuoteClientPage(lang)
			proposal := projectProposal{OneTimeMinor: 600000}
			page.View, page.OrderProposal = "receipt", &proposal
			page.BillingEnabled, page.InvoiceOption = true, true
			page.OrderAcceptance, page.OrderTerms = "Fictional acceptance", &orderTermsCopy{Primary: "Fictional agreement"}
			_, withMethod := serviceQuoteRender(t, "requests.html", page)
			if contact, order := strings.Index(withMethod, `href="/portal/contact?lang=`+lang+`"`), strings.Index(withMethod, `/orders"`); contact < 0 || order < contact {
				t.Fatal("contact corrections are not reachable before placing an order")
			}
			page.InvoiceOption = false
			_, withoutMethod := serviceQuoteRender(t, "requests.html", page)
			if strings.Contains(withoutMethod, `/orders"`) {
				t.Fatal("the customer can submit an order without a payment method")
			}
		})
	}
}

func TestAcceptedScopeIsShownOnceWhenPaymentIsUnavailable(t *testing.T) {
	for _, localized := range []struct {
		lang, scopeLabel, acceptanceHistory, paymentUnavailable string
	}{
		{"en", "What you are ordering", "Proposal acceptance history", "Payment is temporarily unavailable"},
		{"da", "Det du bestiller", "Tidligere accept af tilbud", "Betaling er midlertidigt utilgængelig"},
	} {
		t.Run(localized.lang, func(t *testing.T) {
			proposal := projectProposal{Version: 2, OneTimeMinor: 600000, Scope: "A private customer checklist", Deliverables: "A deployment and handover"}
			page := serviceQuoteClientPage(localized.lang)
			page.View, page.OrderProposal = "receipt", &proposal
			page.OrderAcceptance, page.OrderTerms = "Fictional acceptance", &orderTermsCopy{Primary: "Fictional agreement"}
			page.BillingEnabled = true
			page.Acceptances = []proposalAcceptance{{Proposal: proposal, Current: true}}

			_, withoutMethod := serviceQuoteRender(t, "requests.html", page)
			if strings.Count(withoutMethod, proposal.Scope) != 1 || strings.Count(withoutMethod, proposal.Deliverables) != 1 ||
				strings.Contains(withoutMethod, localized.scopeLabel) || !strings.Contains(withoutMethod, localized.paymentUnavailable) {
				t.Fatal("an unavailable checkout should rely on the acceptance receipt and explain the payment status")
			}

			page.InvoiceOption = true
			_, withMethod := serviceQuoteRender(t, "requests.html", page)
			scope := strings.Index(withMethod, `aria-label="`+localized.scopeLabel+`"`)
			order := strings.Index(withMethod, `/orders"`)
			history := strings.Index(withMethod, `<details class="order-terms"><summary>`+localized.acceptanceHistory+`</summary>`)
			if scope < 0 || order <= scope || history <= order {
				t.Fatal("order review should show the scope before payment and keep the acceptance receipt in its disclosure")
			}
		})
	}
}

func TestCardPaymentOptionsMatchTheReceiptAndConfirmation(t *testing.T) {
	for _, lang := range []string{"en", "da"} {
		for _, order := range []struct {
			name             string
			oneTime, monthly int64
			en, da           string
		}{
			{"one-time", 600000, 0, "Card or MobilePay through Stripe", "Kort eller MobilePay via Stripe"},
			{"monthly", 0, 30000, "Card through Stripe", "Kort via Stripe"},
			{"mixed", 600000, 30000, "Card or MobilePay through Stripe (monthly amounts by card only)", "Kort eller MobilePay via Stripe (månedlige beløb kun med kort)"},
		} {
			t.Run(lang+"/"+order.name, func(t *testing.T) {
				b, _ := cardOrderFixture(t, order.oneTime, order.monthly)
				expected, label := order.en, "Payment: "
				monthlyTiming, invoiceTiming := "charged to your card on the 1st of each month", "invoiced in advance on the 1st"
				if lang == "da" {
					expected, label = order.da, "Betaling: "
					monthlyTiming, invoiceTiming = "trækkes på dit kort den 1. i hver måned", "faktureres forud den 1."
				}
				form, checkout := orderFormFields(t, b, lang)
				if !strings.Contains(checkout, expected) {
					t.Fatalf("the %s checkout does not show %q", order.name, expected)
				}
				form.Set("collection", "card")
				path := "/portal/requests/" + proposalRequestID
				if status, _, _ := b.request(http.MethodPost, path+"/orders", form, b.site.URL); status != http.StatusSeeOther {
					t.Fatalf("placing the %s order returned %d", order.name, status)
				}
				status, receipt, _ := b.request(http.MethodGet, path+"?lang="+lang, nil, "")
				if status != http.StatusOK || !strings.Contains(receipt, "<p>"+expected+". ") {
					t.Errorf("the %s receipt does not show %q", order.name, expected)
				}
				if order.oneTime == 0 && strings.Contains(receipt, "MobilePay") {
					t.Error("the monthly-only receipt offers MobilePay")
				}
				if strings.Contains(receipt, monthlyTiming) != (order.monthly > 0) || strings.Contains(receipt, invoiceTiming) {
					t.Errorf("the %s receipt shows the wrong monthly billing terms", order.name)
				}
				confirmation := checkoutConfirmationBody(t, b)
				if !strings.Contains(confirmation, label+expected+"\n") || (order.oneTime == 0 && strings.Contains(confirmation, "MobilePay")) {
					t.Errorf("the %s confirmation does not record %q", order.name, expected)
				}
			})
		}
	}
}

// placeOrderForConfirmation submits the order form on the request at path and
// returns the order confirmation it queued.
func placeOrderForConfirmation(t *testing.T, b *browserFixture, path string, form url.Values) string {
	t.Helper()
	if status, _, _ := b.request(http.MethodPost, path+"/orders", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("placing the order returned %d", status)
	}
	return checkoutConfirmationBody(t, b)
}

func checkoutConfirmationBody(t *testing.T, b *browserFixture) string {
	t.Helper()
	var body string
	if err := b.pool.QueryRow(t.Context(), `SELECT body FROM portal_mail_outbox WHERE kind='order-confirmation'`).Scan(&body); err != nil {
		t.Fatal(err)
	}
	return body
}

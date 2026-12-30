package identity

import (
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestRequestTemplateSelection exercises the actual response renderer. The
// raw-template lint exception must never leak fields into rendered attributes
// or turn false boolean attributes into selected options.
func TestRequestTemplateSelection(t *testing.T) {
	options := regexp.MustCompile(`<option value="([^"]+)"([^>]*)>`)
	for _, lang := range []string{"en", "da"} {
		for _, product := range []string{"website", "app", "service", "other"} {
			t.Run(lang+"/"+product, func(t *testing.T) {
				response := httptest.NewRecorder()
				request := httptest.NewRequest("GET", "/portal/requests/new?lang="+lang, nil)
				new(browser).renderRequests(response, request, 400, "new", projectRequest{Product: product}, nil, "invalid")
				body := response.Body.String()
				if response.Code != 400 || !strings.Contains(body, `<html lang="`+lang+`">`) || strings.Contains(body, ".Request.Product") || strings.Contains(body, "{{") {
					t.Fatal("actual request renderer leaked template fields or lost presentation state")
				}
				start := strings.Index(body, `<select id="request-product"`)
				if start < 0 {
					t.Fatal("rendered offering selector missing")
				}
				end := strings.Index(body[start:], "</select>")
				if end < 0 {
					t.Fatal("rendered offering selector is incomplete")
				}
				matches := options.FindAllStringSubmatch(body[start:start+end], -1)
				if len(matches) != 4 {
					t.Fatal("rendered offering options changed")
				}
				selected := 0
				for _, option := range matches {
					attributes := strings.TrimSpace(option[2])
					if attributes == "selected" {
						selected++
						if option[1] != product {
							t.Fatal("renderer selected a different offering")
						}
					} else if attributes != "" {
						t.Fatal("renderer emitted an unexpected offering attribute")
					}
				}
				if selected != 1 {
					t.Fatal("renderer did not select exactly one offering")
				}
			})
		}
	}
}

func TestRequestTemplateShowsTheCurrentReceiptStage(t *testing.T) {
	proposal := projectProposal{Version: 2}
	current := proposalAcceptance{Current: true, Proposal: proposal}
	historical := proposalAcceptance{Proposal: projectProposal{Version: 1}}
	withdrawn := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, en, da string
		shared       *projectProposal
		acceptances  []proposalAcceptance
		order        *projectOrder
	}{
		{name: "received", en: "Request received", da: "Forespørgsel modtaget"},
		{name: "history-only", en: "Request received", da: "Forespørgsel modtaget", acceptances: []proposalAcceptance{historical}},
		{name: "ready-for-review", en: "Proposal ready for review", da: "Tilbud klar til gennemgang", shared: &proposal, acceptances: []proposalAcceptance{historical}},
		{name: "accepted", en: "Acceptance recorded — Version 2", da: "Accept registreret — Version 2", shared: &proposal, acceptances: []proposalAcceptance{historical, current}},
		{name: "ordered", en: "Order recorded", da: "Bestilling registreret", shared: &proposal, acceptances: []proposalAcceptance{current}, order: &projectOrder{}},
		{name: "withdrawn", en: "Order withdrawn", da: "Fortrydelse registreret", shared: &proposal, acceptances: []proposalAcceptance{current}, order: &projectOrder{Withdrawn: &withdrawn}},
	} {
		for _, lang := range []string{"en", "da"} {
			t.Run(tc.name+"/"+lang, func(t *testing.T) {
				b := new(browser)
				w := httptest.NewRecorder()
				r := httptest.NewRequest("GET", "/portal/requests/ABCDEFGHIJKLMNOPQRSTUVWXYZ?lang="+lang, nil)
				request := projectRequest{ID: "ABCDEFGHIJKLMNOPQRSTUVWXYZ", Product: "website", Title: "Fictional project"}
				page := b.requestPage(r, "receipt", request, nil, "")
				page.SharedProposal, page.Acceptances, page.Order = tc.shared, tc.acceptances, tc.order
				page.BillingEnabled = page.Order != nil
				page.OriginalAgreement = page.Order != nil
				if err := b.templates().ExecuteTemplate(w, "requests.html", page); err != nil {
					t.Fatal(err)
				}
				want, proposalHeading := tc.en, "Proposal details"
				if lang == "da" {
					want = tc.da
					proposalHeading = "Tilbud"
				}
				body := w.Body.String()
				if strings.Count(body, "<h2>"+want+"</h2>") != 1 {
					t.Errorf("request page does not have a single heading %q for the current stage", want)
				}
				proposalDetails := strings.Contains(body, `<h2 id="shared-proposal">`+proposalHeading+"</h2>")
				if proposalDetails != (tc.shared != nil && tc.name != "accepted") {
					t.Error("the proposal details should be separate only when the current receipt is not already shown")
				}
				if tc.order != nil {
					title := strings.Index(body, "<h1>Fictional project</h1>")
					agreement := strings.Index(body, "/agreement\"")
					payment := strings.Index(body, `id="order-payment"`)
					history := strings.Index(body, `<details class="order-history order-terms">`)
					proposal := strings.Index(body, `id="shared-proposal"`)
					if title < 0 || agreement <= title || payment <= agreement || history <= payment || proposal <= history {
						t.Error("an order should lead with its title, original confirmation and payment, followed by collapsed offer history")
					}
				}
			})
		}
	}
}

func TestRequestTemplatePlacesDomainInstructionsInTheWebsiteTab(t *testing.T) {
	domain := &domainConnection{
		Name: "bakery.example", Domain: "bakery.example", Host: "@", WWW: "www", IPv4: "192.0.2.7",
	}
	for _, tc := range []struct {
		name   string
		order  *projectOrder
		domain *domainConnection
		tab    bool
	}{
		{name: "ordered with only domain details", order: &projectOrder{}, domain: domain, tab: true},
		{name: "ordered without domain details", order: &projectOrder{}},
		{name: "standalone receipt with domain details", domain: domain},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := serviceQuoteClientPage("en")
			page.View, page.Order, page.Domain = "receipt", tc.order, tc.domain
			doc, body := serviceQuoteRender(t, "requests.html", page)
			if strings.Contains(body, `href="#hosted-website">Website</a>`) != tc.tab {
				t.Error("the Website tab must be reachable exactly when there are domain details on an ordered project")
			}
			sections := 0
			for _, section := range serviceQuoteElements(doc, "section") {
				if serviceQuoteAttr(section, "id") != "connect-domain" {
					continue
				}
				sections++
				if (serviceQuoteAttr(section.Parent, "id") == "hosted-website") != tc.tab {
					t.Error("the DNS instructions are in the wrong project section")
				}
			}
			want := 0
			if tc.domain != nil {
				want = 1
			}
			if sections != want {
				t.Errorf("found %d DNS instruction sections, want %d", sections, want)
			}
		})
	}
}

func TestRecordedCardCheckoutShowsAmountForEachAction(t *testing.T) {
	for _, lang := range []string{"en", "da"} {
		t.Run(lang, func(t *testing.T) {
			page := serviceQuoteClientPage(lang)
			page.View = "receipt"
			page.CardOption, page.BillingEnabled = true, true
			page.Order = &projectOrder{Collection: "card", OneTimeMinor: 600000, MonthlyMinor: 30000}
			page.Checkouts = []orderCheckout{
				{Purpose: "one-time", State: "open", URL: "https://checkout.stripe.invalid/once"},
				{Purpose: "monthly", State: "open", URL: "https://checkout.stripe.invalid/monthly"},
			}
			once, monthly := "Continue to payment", "Set up monthly payments"
			onceLabel, monthlyLabel := "One-time amount", "Monthly amount"
			if lang == "da" {
				once, monthly = "Fortsæt til betaling", "Opret månedlig kortbetaling"
				onceLabel, monthlyLabel = "Engangsbeløb", "Månedsbeløb"
			}
			_, body := serviceQuoteRender(t, "requests.html", page)
			for _, checkout := range []struct{ purpose, url, action, amount string }{
				{"one-time", "once", once, onceLabel + " · " + dkk(lang, 6000)},
				{"monthly", "monthly", monthly, monthlyLabel + " · 300 DKK"},
			} {
				id := "checkout-amount-" + checkout.purpose
				label := strings.Index(body, `id="`+id+`">`+checkout.amount+"</strong>")
				action := strings.Index(body, `href="https://checkout.stripe.invalid/`+checkout.url+`" aria-describedby="`+id+`">`+checkout.action+"</a>")
				if label < 0 || action <= label {
					t.Errorf("%s checkout action must follow and reference its price", checkout.purpose)
				}
			}
			if strings.Contains(body, "<dt>"+onceLabel+"</dt>") || strings.Contains(body, "<dt>"+monthlyLabel+"</dt>") {
				t.Error("payment rows already show these amounts")
			}

			page.CardCountryHold = true
			page.Checkouts = page.Checkouts[1:]
			_, body = serviceQuoteRender(t, "requests.html", page)
			if !strings.Contains(body, "<dt>"+onceLabel+"</dt><dd>"+dkk(lang, 6000)+"</dd>") ||
				strings.Contains(body, "checkout.stripe.invalid/once") {
				t.Error("unavailable checkout must show the recorded amount without a payment link")
			}
		})
	}
}

func TestRecordedCardReceiptShowsTheEndOfMonthlyBilling(t *testing.T) {
	for _, tc := range []struct{ lang, state, end, schedule string }{
		{"en", "Cancelled", "Monthly billing ends", "charged to your card on the 1st"},
		{"da", "Opsagt", "Månedlig betaling slutter", "trækkes på dit kort den 1."},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			page := serviceQuoteClientPage(tc.lang)
			page.View = "receipt"
			page.CardOption, page.BillingEnabled = true, true
			page.Order = &projectOrder{
				Collection:   "card",
				MonthlyMinor: 30000,
				End:          &orderEnd{LastMonth: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)},
			}
			page.Checkouts = []orderCheckout{{Purpose: "monthly", State: "paid"}}
			_, body := serviceQuoteRender(t, "requests.html", page)
			if !strings.Contains(body, "<span>"+tc.state+"</span>") ||
				strings.Contains(body, "Active, charged") || strings.Contains(body, "Aktiv, trækkes") {
				t.Error("the monthly checkout should imply neither a payment nor a renewal after the order ends")
			}

			page.Checkouts = nil
			_, body = serviceQuoteRender(t, "requests.html", page)
			if !strings.Contains(body, "<dd>300 DKK</dd>") ||
				!strings.Contains(body, "<dt>"+tc.end+"</dt>") || !strings.Contains(body, "2026-12") ||
				strings.Contains(body, tc.schedule) {
				t.Error("the receipt should show the amount and final month without an ongoing schedule")
			}
		})
	}
}

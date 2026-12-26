// cspell:words Jeg deler kontakt fakturaoplysninger regnskab fakturaer betaler kort Læs mere Privatliv
package identity

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// TestOrderPageSaysWhoReceivesTheDetails keeps the disclosure where the customer orders
// (#688), not only in the notice behind the footer link: in the order form, read out with
// its button, whichever way the customer pays. An internal order is the company's own and
// gets none.
func TestOrderPageSaysWhoReceivesTheDetails(t *testing.T) {
	for lang, want := range map[string]struct{ line, href string }{
		"en": {"I share your contact and billing details with Numina for accounting and invoices and, if you pay by card or MobilePay, with Stripe. Read more under Privacy and cookies.", "/privacy/"},
		"da": {"Jeg deler dine kontakt- og fakturaoplysninger med Numina til regnskab og fakturaer og med Stripe, hvis du betaler med kort eller MobilePay. Læs mere under Privatliv og cookies.", "/da/privacy/"},
	} {
		for _, option := range []struct {
			name                    string
			invoice, card, internal bool
		}{{"invoice", true, false, false}, {"card", false, true, false}, {"both", true, true, false}, {"internal", false, false, true}} {
			t.Run(lang+"/"+option.name, func(t *testing.T) {
				page := serviceQuoteClientPage(lang)
				page.BillingEnabled, page.InvoiceOption, page.CardOption, page.InternalOption = true, option.invoice, option.card, option.internal
				page.OrderAcceptance, page.OrderProposal = "fictional-accepted-proposal", &projectProposal{OneTimeMinor: 600000}
				page.OrderTerms = &orderTermsCopy{Primary: "Fictional agreement"}
				doc, body := serviceQuoteRender(t, "requests.html", page)
				var form *html.Node
				for _, node := range serviceQuoteElements(doc, "form") {
					if strings.HasSuffix(serviceQuoteAttr(node, "action"), "/orders") {
						form = node
					}
				}
				if form == nil {
					t.Fatal("the page has no order form")
				}
				var line, button *html.Node
				for _, node := range serviceQuoteElements(form, "p") {
					if serviceQuoteAttr(node, "id") == "order-privacy" {
						line = node
					}
				}
				for _, node := range serviceQuoteElements(form, "button") {
					if serviceQuoteAttr(node, "type") == "submit" {
						button = node
					}
				}
				if button == nil {
					t.Fatal("the order form has no order button")
				}
				if option.internal {
					if strings.Contains(body, "order-privacy") {
						t.Error("an internal order shows who receives a customer's details")
					}
					return
				}
				if line == nil || serviceQuoteText(line) != want.line {
					t.Fatal("the order form does not say who receives the customer's details")
				}
				if links := serviceQuoteElements(line, "a"); len(links) != 1 || serviceQuoteAttr(links[0], "href") != want.href {
					t.Errorf("the line does not link to the privacy notice at %s", want.href)
				}
				if strings.Index(body, `id="order-privacy"`) > strings.Index(body, `aria-describedby="order-privacy"`) {
					t.Error("the line comes after the order button")
				}
				if serviceQuoteAttr(button, "aria-describedby") != "order-privacy" {
					t.Error("the order button is not described by the line")
				}
			})
		}
	}
}

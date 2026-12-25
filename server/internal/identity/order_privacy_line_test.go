// cspell:words Jeg deler kontakt fakturaoplysninger regnskab fakturaer betaler kort Læs mere Privatliv
package identity

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// TestOrderPageSaysWhoReceivesTheDetails keeps the disclosure where the customer orders
// (#688), not only in the notice behind the footer link. An internal order is the
// company's own and gets none.
func TestOrderPageSaysWhoReceivesTheDetails(t *testing.T) {
	for lang, want := range map[string]struct{ line, link, order, internal string }{
		"en": {
			line:  "I share your contact and billing details with Numina for accounting and invoices and, if you pay by card or MobilePay, with Stripe. Read more under ",
			link:  `/privacy/">Privacy and cookies</a>.`,
			order: ">Order with obligation to pay</button>", internal: ">Place internal order</button>",
		},
		"da": {
			line:  "Jeg deler dine kontakt- og fakturaoplysninger med Numina til regnskab og fakturaer og med Stripe, hvis du betaler med kort eller MobilePay. Læs mere under ",
			link:  `/da/privacy/">Privatliv og cookies</a>.`,
			order: ">Bestil med betalingspligt</button>", internal: ">Afgiv intern bestilling</button>",
		},
	} {
		for _, internal := range []bool{false, true} {
			page := serviceQuoteClientPage(lang)
			page.BillingEnabled, page.InvoiceOption, page.InternalOption = true, !internal, internal
			page.OrderAcceptance, page.OrderProposal = "fictional-accepted-proposal", &projectProposal{OneTimeMinor: 600000}
			page.OrderTerms = &orderTermsCopy{Primary: "Fictional agreement"}
			_, body := serviceQuoteRender(t, "requests.html", page)
			button := want.order
			if internal {
				button = want.internal
			}
			form, _, found := strings.Cut(html.UnescapeString(body), button)
			if !found {
				t.Fatalf("%s, internal %t: the page has no order button", lang, internal)
			}
			_, rest, shown := strings.Cut(form, want.line)
			if shown == internal {
				t.Errorf("%s, internal %t: the line about who receives the details is shown: %t", lang, internal, shown)
			}
			if shown {
				if link, _, _ := strings.Cut(rest, "</p>"); !strings.HasSuffix(link, want.link) {
					t.Errorf("%s: the line does not link to the privacy notice: %q", lang, link)
				}
			}
		}
	}
}

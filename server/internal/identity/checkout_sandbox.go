package identity

import (
	"errors"
	"time"

	"github.com/devantler-tech/business-site/server/internal/stripe"
)

// SandboxCheckoutOrders uses the portal's catalogue and card checkout builder
// without placing an order, looking up a contact or sending mail.
func SandboxCheckoutOrders(taxRate string, now time.Time) ([]stripe.SandboxOrder, error) {
	cfg := &CardBilling{TaxRate: taxRate, Now: func() time.Time { return now }}
	danish := saleVAT{Treatment: vatDanish, Country: "DK"}
	private := saleVAT{Treatment: vatEUPrivate, Country: "DE"}
	company := saleVAT{Treatment: vatEUReverse, Country: "DE", Number: "DE000000000"}
	// Some extras fit only an app or only a website. Internal and earlier
	// orders can also bill one Pace tier with hosting. New customer orders
	// leave it out until completion.
	var orders []stripe.SandboxOrder
	for _, test := range []struct {
		name, product, lang string
		vat                 saleVAT
		extras              bool
		tier                string
	}{
		{"private", "website", "da", private, false, ""},
		{"business", "website", "en", danish, false, ""},
		{"website with add-ons", "website", "da", danish, true, ""},
		{"app with add-ons", "app", "en", danish, true, ""},
		{"Slow Pace", "service", "da", danish, true, "slow"},
		{"Medium Pace", "service", "en", danish, true, "medium"},
		{"Fast Pace", "service", "da", danish, true, "fast"},
		{"EU company", "website", "en", company, false, ""},
	} {
		quote, ok := generatedProposal(test.product, "Stripe", test.lang, true)
		if !ok {
			return nil, errors.New("missing sandbox offering")
		}
		o := projectOrder{ID: secret(), VAT: test.vat, MonthlyFrom: firstOfNextMonth(now)}
		if test.extras {
			for _, a := range availableAddons(test.product, true) {
				if a.Tier == "" || a.Tier == test.tier {
					o.Addons = append(o.Addons, orderAddon{ID: a.ID, Kind: a.Kind, UnitMinor: a.Price * 100, Quantity: a.units()})
				}
			}
		}
		setup, monthly := addonTotals(o.Addons)
		o.OneTimeMinor, o.MonthlyMinor = quote.OneTimeMinor+setup, quote.MonthlyMinor+monthly
		if test.tier != "" {
			o.OneTimeMinor = 0 // Only the monthly page differs between tiers.
		}
		order := stripe.SandboxOrder{Name: test.name}
		const email = "checkout@example.com"
		if o.VAT.Reverse() {
			if !withoutVAT(&o.OneTimeMinor, &o.MonthlyMinor) {
				return nil, errVATAmount
			}
			customer := o.reverseChargeCustomer(billingProfile{
				Name: "Example GmbH", Email: email,
				Billing: billingDetails{Street: "Example 1", Zip: "10115", City: "Berlin"},
			}, test.lang)
			order.Customer = &customer
		}
		back := "https://example.com/requests/" + o.ID + "?lang=" + test.lang
		for _, purpose := range cardPurposes(o.OneTimeMinor, o.MonthlyMinor) {
			order.Pages = append(order.Pages, o.cardCheckout(quote, purpose, test.lang, email, back, cfg))
		}
		orders = append(orders, order)
	}
	return orders, nil
}

// SandboxOfferProductOrders uses the accepted one-time prices in fictional
// standalone orders to check the three configured Stripe Test mode products.
func SandboxOfferProductOrders(taxRate string, products map[string]string) ([]stripe.SandboxOrder, error) {
	offers := [...]struct{ key, name string }{
		{"website", "website"}, {"app", "web app"}, {"service", "integration"},
	}
	invalidProducts := errors.New("one distinct Stripe product is required for each one-time offer")
	if len(products) != len(offers) {
		return nil, invalidProducts
	}
	seen := make(map[string]bool, len(offers))
	var orders []stripe.SandboxOrder
	for _, offer := range offers {
		id := products[offer.key]
		if !stripe.ValidProductID(id) || seen[id] {
			return nil, invalidProducts
		}
		seen[id] = true
		quote, ok := catalogueProposal(projectRequest{
			Product: offer.key, Title: "Fixture project", Preferences: requestPreferences{Hosting: "standalone"},
		}, "en", false)
		if !ok || quote.OneTimeMinor <= 100 || quote.MonthlyMinor != 0 {
			return nil, errors.New("missing one-time sandbox offering")
		}
		quote.CatalogueOneTimeMinor = quote.OneTimeMinor
		quote.OneTimeMinor -= 100 // A fictional accepted quote differs from the catalogue price.
		order := projectOrder{ID: secret(), OneTimeMinor: quote.OneTimeMinor, VAT: saleVAT{Treatment: vatDanish, Country: "DK"}}
		back := "https://example.com/requests/" + order.ID + "?lang=en"
		page := order.cardCheckout(quote, "one-time", "en", "checkout@example.com", back, &CardBilling{TaxRate: taxRate})
		page.Lines[0].ProductID = id
		orders = append(orders, stripe.SandboxOrder{Name: offer.name, Pages: []stripe.Checkout{page}})
	}
	return orders, nil
}

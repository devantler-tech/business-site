package identity

import (
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/stripe"
)

func TestCheckoutSandboxCoversTheCatalogue(t *testing.T) {
	orders, err := SandboxCheckoutOrders("txr_fixture", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	covered := map[string]bool{}
	var plainHosting, withExtras bool
	for _, order := range orders {
		for _, page := range order.Pages {
			tiers := 0
			for _, line := range page.Lines {
				if line.Addon == "" {
					continue
				}
				a, ok := findAddon(line.Addon)
				if !ok || line.Monthly != (a.Kind == "monthly") || line.AmountMinor != a.Price*100*int64(a.units()) {
					t.Fatal("wrong add-on period or price")
				}
				if a.Tier != "" {
					tiers++
				}
				covered[a.ID] = true
			}
			if tiers > 1 {
				t.Fatal("one order cannot have two Pace tiers")
			}
			if page.Mode == "subscription" {
				plainHosting = plainHosting || len(page.Lines) == 1
				withExtras = withExtras || len(page.Lines) > 1 && tiers == 0
			}
		}
	}
	if !plainHosting || !withExtras {
		t.Fatal("missing hosting with or without extras")
	}
	for _, a := range offerings.Addons {
		if !covered[a.ID] {
			t.Errorf("missing add-on %s", a.ID)
		}
	}
}

func TestOneTimeOfferCardCheckout(t *testing.T) {
	for _, offer := range []struct {
		name, product string
		acceptedMinor int64
	}{
		{"website", "website", 576300},
		{"app", "app", 1371700},
		{"integration", "service", 892900},
	} {
		t.Run(offer.name, func(t *testing.T) {
			quote, ok := catalogueProposal(projectRequest{
				Product: offer.product, Title: "Fixture project", Preferences: requestPreferences{Hosting: "standalone"},
			}, "en", false)
			if !ok || quote.OneTimeMinor == offer.acceptedMinor {
				t.Fatal("fixture needs a catalogue offer with a different one-time price")
			}
			quote.CatalogueOneTimeMinor, quote.OneTimeMinor = quote.OneTimeMinor, offer.acceptedMinor
			order := projectOrder{
				ID: "fixture-" + offer.product, OneTimeMinor: quote.OneTimeMinor, MonthlyMinor: quote.MonthlyMinor,
				VAT: saleVAT{Treatment: vatDanish, Country: "DK"},
			}
			purposes := cardPurposes(order.OneTimeMinor, order.MonthlyMinor)
			if len(purposes) != 1 || purposes[0] != "one-time" {
				t.Fatalf("checkout purposes = %v, want [one-time]", purposes)
			}

			fake := &fakeStripe{keys: map[string]string{}, bodies: map[string]string{}}
			server := httptest.NewServer(fake)
			t.Cleanup(server.Close)
			client, err := stripe.New(server.URL, "rk_test_fixture", server.Client().Transport)
			if err != nil {
				t.Fatal(err)
			}
			checkout := order.cardCheckout(quote, purposes[0], "en", "", "https://portal.example.invalid/requests/fixture?lang=en", &CardBilling{TaxRate: "txr_fixture"})
			if _, err := client.CreateCheckout(t.Context(), "fixture-checkout", checkout); err != nil {
				t.Fatal(err)
			}
			requests := fake.sessions()
			if len(requests) != 1 {
				t.Fatalf("checkout requests = %d, want 1", len(requests))
			}
			form := requests[0]
			for field, want := range map[string]string{
				"mode":                                   "payment",
				"client_reference_id":                    order.ID,
				"metadata[portal_order]":                 order.ID,
				"line_items[0][quantity]":                "1",
				"line_items[0][price_data][currency]":    "dkk",
				"line_items[0][price_data][unit_amount]": strconv.FormatInt(offer.acceptedMinor, 10),
			} {
				if got := form.Get(field); got != want {
					t.Errorf("%s = %q, want %q", field, got, want)
				}
			}
			for field := range form {
				if strings.Contains(field, "[recurring]") || strings.HasPrefix(field, "subscription_data[") ||
					strings.HasPrefix(field, "line_items[") && !strings.HasPrefix(field, "line_items[0]") {
					t.Errorf("unexpected checkout field %s", field)
				}
			}
		})
	}
}

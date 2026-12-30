package identity

import (
	"testing"
	"time"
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

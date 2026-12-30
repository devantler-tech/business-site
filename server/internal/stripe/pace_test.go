package stripe

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"
)

func TestApplyPaceChangePreservesOtherItemsAndRecoversALostReply(t *testing.T) {
	fixture := newPaceSubscriptionFixture(t)
	fixture.loseReply = true
	err := fixture.client.ApplyPaceChange(t.Context(), fixture.change, fixture.clock)
	if err == nil {
		t.Fatal("a lost response was treated as confirmed")
	}
	if err := fixture.client.ApplyPaceChange(t.Context(), fixture.change, fixture.clock); err != nil {
		t.Fatal("the already applied change did not reconcile", err)
	}
	fixture.advancePastRenewal()
	if err := fixture.client.ApplyPaceChange(t.Context(), fixture.change, fixture.clock); err != nil {
		t.Fatal("a confirmed provider change could not be reconciled after renewal", err)
	}
	if fixture.updates != 1 {
		t.Fatalf("the subscription was updated %d times", fixture.updates)
	}
	for name, value := range map[string]string{
		"proration_behavior":           "none",
		"metadata[portal_pace_change]": fixture.change.Agreement,
		"items[0][id]":                 "si_slow",
		"items[0][price]":              "price_medium",
		"items[0][quantity]":           "1",
		"items[0][tax_rates][0]":       "txr_danish",
	} {
		if got := fixture.form.Get(name); got != value {
			t.Errorf("%s = %q, want %q", name, got, value)
		}
	}
	if fixture.form.Has("billing_cycle_anchor") || fixture.form.Has("items[1][id]") || fixture.form.Get("items[0][deleted]") != "" {
		t.Fatal("the update touched the anchor or an unrelated item")
	}
}

func TestApplyPaceChangeRefusesForeignOrChangedBilling(t *testing.T) {
	for name, alter := range map[string]func(*paceSubscriptionFixture){
		"another order": func(f *paceSubscriptionFixture) {
			f.subscription["metadata"] = map[string]string{"portal_order": "OTHER"}
		},
		"managed schedule":  func(f *paceSubscriptionFixture) { f.subscription["schedule"] = "sub_sched_external" },
		"wrong Stripe mode": func(f *paceSubscriptionFixture) { f.subscription["livemode"] = true },
		"different tax rate": func(f *paceSubscriptionFixture) {
			f.items[0]["tax_rates"] = []TaxRate{{ID: "txr_different", Active: true, Inclusive: true, Percentage: 25}}
		},
		"earlier billing cycle": func(f *paceSubscriptionFixture) {
			f.items[0]["current_period_end"] = f.change.RenewAt.AddDate(0, -1, 0).Unix()
		},
		"wrong catalogue amount": func(f *paceSubscriptionFixture) { f.price["unit_amount"] = 150_100 },
		"expired agreement":      func(f *paceSubscriptionFixture) { f.now = f.change.RenewAt.Add(2 * time.Minute) },
		"before withdrawal closes": func(f *paceSubscriptionFixture) {
			f.now = f.change.ReadyAt.Add(-time.Second)
		},
		"too close to the renewal": func(f *paceSubscriptionFixture) {
			f.now = f.change.RenewAt.Add(-time.Minute)
		},
		"extra add-on in the agreement": func(f *paceSubscriptionFixture) {
			f.change.After = append(f.change.After, Line{Addon: "login", AmountMinor: 9900, Monthly: true})
		},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newPaceSubscriptionFixture(t)
			alter(fixture)
			if err := fixture.client.ApplyPaceChange(t.Context(), fixture.change, fixture.clock); !errors.Is(err, ErrPaceSubscriptionChanged) || fixture.updates != 0 {
				t.Fatalf("changed billing was admitted: %v, %d writes", err, fixture.updates)
			}
		})
	}
}

func TestApplyPaceChangeCanEndPaceWithoutEndingHosting(t *testing.T) {
	fixture := newPaceSubscriptionFixture(t)
	fixture.change.After = fixture.change.After[:2]
	fixture.change.Price = ""
	if err := fixture.client.ApplyPaceChange(t.Context(), fixture.change, fixture.clock); err != nil {
		t.Fatal(err)
	}
	if fixture.form.Get("items[0][id]") != "si_slow" || fixture.form.Get("items[0][deleted]") != "true" || fixture.form.Has("cancel_at") {
		t.Fatal("ending Pace did not remove only its Stripe item")
	}
}

func TestApplyPaceChangeCanVerifyTheEndOfAFuturePlan(t *testing.T) {
	fixture := newPaceSubscriptionFixture(t)
	fixture.change.Before, fixture.change.After = fixture.change.Before[:2], fixture.change.After[:2]
	fixture.change.Price = ""
	fixture.items = fixture.items[:2]
	correct := append([]map[string]any(nil), fixture.items...)
	fixture.now = fixture.change.ReadyAt.Add(-time.Second)
	if err := fixture.client.ApplyPaceChange(t.Context(), fixture.change, fixture.clock); !errors.Is(err, ErrPaceSubscriptionChanged) {
		t.Fatalf("an early verification was accepted: %v", err)
	}
	fixture.now = fixture.change.RenewAt.Add(time.Hour)
	for _, item := range fixture.items {
		item["current_period_end"] = fixture.change.RenewAt.AddDate(0, 1, 0).Unix()
	}
	fixture.items = fixture.items[:1]
	if err := fixture.client.ApplyPaceChange(t.Context(), fixture.change, fixture.clock); !errors.Is(err, ErrPaceSubscriptionChanged) {
		t.Fatalf("a bill with a missing item was accepted: %v", err)
	}
	fixture.items = correct
	if err := fixture.client.ApplyPaceChange(t.Context(), fixture.change, fixture.clock); err != nil {
		t.Fatal("the unchanged hosting bill did not reconcile after renewal", err)
	}
	if fixture.updates != 0 {
		t.Fatal("ending the future plan sent a Stripe mutation")
	}
}

func TestApplyPaceChangeCanStartPaceWithoutReplacingHosting(t *testing.T) {
	fixture := newPaceSubscriptionFixture(t)
	fixture.change.Before = fixture.change.Before[:2]
	fixture.items = fixture.items[:2]
	if err := fixture.client.ApplyPaceChange(t.Context(), fixture.change, fixture.clock); err != nil {
		t.Fatal(err)
	}
	if fixture.form.Has("items[0][id]") || fixture.form.Get("items[0][price]") != "price_medium" {
		t.Fatal("starting Pace tried to replace an existing Stripe item")
	}
}

func TestApplyPaceChangeRefusesToConfirmAnUnexpectedInvoice(t *testing.T) {
	fixture := newPaceSubscriptionFixture(t)
	fixture.extraInvoice = true
	for range 2 {
		if err := fixture.client.ApplyPaceChange(t.Context(), fixture.change, fixture.clock); !errors.Is(err, ErrPaceSubscriptionChanged) {
			t.Fatalf("the provider change was confirmed despite an unexpected invoice: %v", err)
		}
	}
	fixture.advancePastRenewal()
	if err := fixture.client.ApplyPaceChange(t.Context(), fixture.change, fixture.clock); !errors.Is(err, ErrPaceSubscriptionChanged) {
		t.Fatalf("the renewal hid an unexpected earlier invoice: %v", err)
	}
	if fixture.updates != 1 {
		t.Fatal("an unexpected Stripe invoice caused another subscription update")
	}
}

func TestResolvePacePriceBindsTheExactApprovedCataloguePrice(t *testing.T) {
	fixture := newPaceSubscriptionFixture(t)
	id, err := fixture.client.ResolvePacePrice(t.Context(), "Medium Pace", "pace-medium", 150_000)
	if err != nil || id != "price_medium" {
		t.Fatalf("the approved monthly price was not resolved: %q, %v", id, err)
	}
	for name, vary := range map[string]func(*paceSubscriptionFixture){
		"an archived price":  func(f *paceSubscriptionFixture) { f.price["active"] = false },
		"a different amount": func(f *paceSubscriptionFixture) { f.price["unit_amount"] = 150_100 },
		"another plan": func(f *paceSubscriptionFixture) {
			f.price["product"] = map[string]any{"metadata": map[string]string{"portal_addon": "pace-slow"}}
		},
		"a different lookup key":  func(f *paceSubscriptionFixture) { f.price["lookup_key"] = "different-plan" },
		"a partial provider page": func(f *paceSubscriptionFixture) { f.morePrices = true },
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newPaceSubscriptionFixture(t)
			vary(fixture)
			id, err := fixture.client.ResolvePacePrice(t.Context(), "Medium Pace", "pace-medium", 150_000)
			if id != "" || !errors.Is(err, ErrPaceSubscriptionChanged) || fixture.updates != 0 {
				t.Fatalf("the conflicting catalogue price was accepted: %q, %v", id, err)
			}
		})
	}
}

// A price the portal agreed with a customer must not depend on somebody having
// typed it into Stripe first. It is created once, exactly as agreed.
func TestResolvePacePriceCreatesAMissingPriceOnce(t *testing.T) {
	const lookup = "devantler-portal-pace-medium-dkk-150000"
	for name, tc := range map[string]struct {
		fail    bool
		created string
		amount  int64
		want    error
	}{
		"created as agreed":            {created: "pace-medium", amount: 150_000},
		"Stripe returns another price": {created: "pace-medium", amount: 150_100, want: ErrPaceSubscriptionChanged},
		"Stripe returns another plan":  {created: "pace-slow", amount: 150_000, want: ErrPaceSubscriptionChanged},
		"Stripe fails once":            {fail: true, created: "pace-medium", amount: 150_000, want: &Error{Status: http.StatusInternalServerError, Code: "api_error"}},
	} {
		t.Run(name, func(t *testing.T) {
			var stored []map[string]any
			var forms []url.Values
			failures := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/prices" {
					t.Errorf("unexpected provider request %s %s", r.Method, r.URL.Path)
				}
				if r.Method == http.MethodGet {
					_ = json.NewEncoder(w).Encode(map[string]any{"data": stored})
					return
				}
				_ = r.ParseForm()
				forms = append(forms, r.PostForm)
				if r.Header.Get("Idempotency-Key") != "" {
					t.Error("Stripe would answer with the same failure for a day")
				}
				if tc.fail && failures == 0 {
					failures++
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = w.Write([]byte(`{"error":{"type":"api_error"}}`))
					return
				}
				price := map[string]any{
					"id": "price_created", "lookup_key": lookup, "active": true, "livemode": false, "billing_scheme": "per_unit",
					"currency": "dkk", "unit_amount": tc.amount, "tax_behavior": "unspecified",
					"recurring": map[string]any{"interval": "month", "interval_count": 1, "usage_type": "licensed"},
					"product":   map[string]any{"metadata": map[string]string{"portal_addon": tc.created}},
				}
				stored = append(stored, price)
				_ = json.NewEncoder(w).Encode(price)
			}))
			defer server.Close()
			client, err := New(server.URL, "rk_test_fixture", server.Client().Transport)
			if err != nil {
				t.Fatal(err)
			}
			id, err := client.ResolvePacePrice(t.Context(), "Medium Pace", "pace-medium", 150_000)
			if tc.want != nil {
				var refused, want *Error
				if errors.As(tc.want, &want) {
					if !errors.As(err, &refused) || *refused != *want {
						t.Fatalf("the failure was not reported: %v", err)
					}
				} else if !errors.Is(err, tc.want) {
					t.Fatalf("a different price was accepted: %v", err)
				}
				if id != "" {
					t.Fatalf("a refused price has the id %q", id)
				}
				if !tc.fail {
					return
				}
				// The next attempt creates the price as if nothing had happened.
				forms = nil
				id, err = client.ResolvePacePrice(t.Context(), "Medium Pace", "pace-medium", 150_000)
			}
			if err != nil || id != "price_created" {
				t.Fatalf("the missing price was not created: %q, %v", id, err)
			}
			want := url.Values{
				"currency": {"dkk"}, "unit_amount": {"150000"}, "recurring[interval]": {"month"}, "lookup_key": {lookup},
				"product_data[name]": {"Medium Pace"}, "product_data[metadata][portal_addon]": {"pace-medium"}, "expand[]": {"product"},
			}
			if len(forms) != 1 || forms[0].Encode() != want.Encode() {
				t.Fatalf("the price was not created as agreed: %v", forms)
			}
			if again, err := client.ResolvePacePrice(t.Context(), "Medium Pace", "pace-medium", 150_000); err != nil || again != id || len(forms) != 1 {
				t.Fatalf("the created price was not used again: %q, %v, %d created", again, err, len(forms))
			}
		})
	}
}

type paceSubscriptionFixture struct {
	client       *Client
	change       PaceChange
	now          time.Time
	subscription map[string]any
	items        []map[string]any
	price        map[string]any
	form         url.Values
	updates      int
	loseReply    bool
	extraInvoice bool
	morePrices   bool
}

func (f *paceSubscriptionFixture) clock() time.Time { return f.now }

func (f *paceSubscriptionFixture) advancePastRenewal() {
	f.now = f.change.RenewAt.Add(time.Hour)
	f.subscription["latest_invoice"] = "in_renewal"
	for _, item := range f.items {
		item["current_period_end"] = f.change.RenewAt.AddDate(0, 1, 0).Unix()
	}
}

func (f *paceSubscriptionFixture) renewalInvoices() []map[string]any {
	previous, created := "in_current", f.change.RenewAt.AddDate(0, -1, 0)
	if f.extraInvoice {
		previous, created = "in_unexpected", f.change.RenewAt.Add(-time.Hour)
	}
	entry := func(id string, at time.Time, reason string) map[string]any {
		return map[string]any{
			"id": id, "created": at.Unix(), "livemode": false, "currency": "dkk", "billing_reason": reason,
			"parent": map[string]any{"subscription_details": map[string]string{"subscription": f.change.Subscription}},
		}
	}
	return []map[string]any{entry("in_renewal", f.change.RenewAt, "subscription_cycle"), entry(previous, created, "subscription_cycle")}
}

func newPaceSubscriptionFixture(t *testing.T) *paceSubscriptionFixture {
	t.Helper()
	f := &paceSubscriptionFixture{}
	renewal := time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)
	f.now = renewal.Add(-24 * time.Hour)
	base := Line{AmountMinor: 9900, Monthly: true}
	stats := Line{Addon: "statistics", AmountMinor: 7500, Monthly: true}
	f.change = PaceChange{
		Subscription: "sub_pace", Order: "ORDER", Agreement: "AGREEMENT", TaxRate: "txr_danish",
		RenewAt: renewal, ReadyAt: renewal.Add(-3 * 24 * time.Hour), Price: "price_medium",
		Before: []Line{base, stats, {Addon: "pace-slow", AmountMinor: 50_000, Monthly: true}},
		After:  []Line{base, stats, {Addon: "pace-medium", AmountMinor: 150_000, Monthly: true}},
	}
	price := func(id, addon string, amount int64) map[string]any {
		metadata := map[string]string{"portal_addon": addon}
		if addon == "" {
			metadata = map[string]string{"portal_line": "order"}
		}
		return map[string]any{
			"id": id, "active": true, "livemode": false, "billing_scheme": "per_unit",
			"currency": "dkk", "unit_amount": amount, "tax_behavior": "unspecified",
			"recurring": map[string]any{"interval": "month", "interval_count": 1, "usage_type": "licensed"},
			"product":   map[string]any{"id": "prod_" + id, "metadata": metadata},
		}
	}
	item := func(id string, price map[string]any) map[string]any {
		return map[string]any{
			"id": id, "quantity": 1, "price": price, "current_period_end": renewal.Unix(),
			"tax_rates": []TaxRate{{ID: "txr_danish", Active: true, Inclusive: true, Percentage: 25}},
		}
	}
	f.price = price("price_medium", "pace-medium", 150_000)
	f.price["lookup_key"] = "devantler-portal-pace-medium-dkk-150000"
	f.items = []map[string]any{
		item("si_hosting", price("price_hosting", "", 9900)),
		item("si_stats", price("price_stats", "statistics", 7500)),
		item("si_slow", price("price_slow", "pace-slow", 50_000)),
	}
	f.subscription = map[string]any{
		"id": "sub_pace", "livemode": false, "status": "active", "currency": "dkk",
		"collection_method": "charge_automatically", "billing_cycle_anchor": renewal.AddDate(0, -3, 0).Unix(),
		"latest_invoice": "in_current", "automatic_tax": map[string]bool{"enabled": false},
		"metadata": map[string]string{"portal_order": f.change.Order},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/prices":
			if r.URL.Query().Get("lookup_keys[]") != "devantler-portal-pace-medium-dkk-150000" ||
				r.URL.Query().Get("expand[]") != "data.product" {
				t.Error("the provider price lookup did not bind the offer or read its product")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"has_more": f.morePrices, "data": []map[string]any{f.price}})
			return
		case r.Method == http.MethodGet && r.URL.Path == "/v1/invoices":
			if r.URL.Query().Get("subscription") != f.change.Subscription || r.URL.Query().Get("limit") != "2" {
				t.Error("the reconciliation did not request the subscription's two most recent invoices")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": f.renewalInvoices()})
			return
		case r.Method == http.MethodGet && r.URL.Path == "/v1/prices/price_medium":
			_ = json.NewEncoder(w).Encode(f.price)
			return
		case r.Method == http.MethodPost && r.URL.Path == "/v1/subscriptions/sub_pace":
			f.updates++
			_ = r.ParseForm()
			f.form = r.PostForm
			if r.Header.Get("Idempotency-Key") != "portal-pace-"+f.change.Agreement {
				t.Error("the provider write was not bound to the agreement")
			}
			switch {
			case r.PostForm.Get("items[0][deleted]") == "true":
				f.items = f.items[:2]
			case !r.PostForm.Has("items[0][id]"):
				f.items = append(f.items, item("si_added", f.price))
			default:
				f.items[2] = item("si_slow", f.price)
			}
			f.subscription["metadata"] = map[string]string{
				"portal_order": f.change.Order, "portal_pace_change": f.change.Agreement,
				"portal_pace_invoice": r.PostForm.Get("metadata[portal_pace_invoice]"),
				"portal_pace_renewal": strconv.FormatInt(renewal.Unix(), 10),
			}
			if f.extraInvoice {
				f.subscription["latest_invoice"] = "in_unexpected"
			}
			if f.loseReply {
				w.WriteHeader(http.StatusGatewayTimeout)
				return
			}
		case r.Method != http.MethodGet || r.URL.Path != "/v1/subscriptions/sub_pace":
			t.Errorf("unexpected provider request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		f.subscription["items"] = map[string]any{"has_more": false, "data": f.items}
		_ = json.NewEncoder(w).Encode(f.subscription)
	}))
	t.Cleanup(server.Close)
	var err error
	f.client, err = New(server.URL, "rk_test_fixture", server.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// Undoing a withdrawn change starts from the bill with it, whether or not
// Stripe ever confirmed it, and returns to the bill agreed before.
func TestApplyPaceChangeUndoesAnUnconfirmedChange(t *testing.T) {
	for name, applied := range map[string]bool{"applied": true, "never applied": false} {
		t.Run(name, func(t *testing.T) {
			f := newPaceSubscriptionFixture(t)
			undo := f.change
			undo.Before, undo.After = f.change.Before, f.change.Before[:2]
			undo.Price, undo.Undo = "", true
			f.subscription["status"] = "past_due"
			want := 1
			if !applied {
				f.items, want = f.items[:2], 0
			}
			for range 2 {
				if err := f.client.ApplyPaceChange(t.Context(), undo, f.clock); err != nil {
					t.Fatal(err)
				}
			}
			if f.updates != want || len(f.items) != 2 {
				t.Fatalf("%d updates left %d items", f.updates, len(f.items))
			}
		})
	}
}

func TestApplyPaceChangeAcceptsOnlyTheAgreedEnd(t *testing.T) {
	f := newPaceSubscriptionFixture(t)
	end := f.change.RenewAt.AddDate(0, 3, 0)
	f.subscription["cancel_at"] = end.Unix()
	if err := f.client.ApplyPaceChange(t.Context(), f.change, f.clock); !errors.Is(err, ErrPaceSubscriptionChanged) || f.updates != 0 {
		t.Fatalf("an unknown end was accepted: %v", err)
	}
	f.change.CancelAt = end
	if err := f.client.ApplyPaceChange(t.Context(), f.change, f.clock); err != nil || f.updates != 1 {
		t.Fatalf("the agreed end was refused: %v", err)
	}
}

func TestApplyPaceChangeOnlyVerifiesAPlanStripeAlreadyHas(t *testing.T) {
	f := newPaceSubscriptionFixture(t)
	f.change.After, f.change.Price = f.change.Before, "price_slow"
	if err := f.client.ApplyPaceChange(t.Context(), f.change, f.clock); err != nil || f.updates != 0 {
		t.Fatalf("the plan Stripe has was not confirmed as is: %v, %d updates", err, f.updates)
	}
	f.items = f.items[:2]
	if err := f.client.ApplyPaceChange(t.Context(), f.change, f.clock); !errors.Is(err, ErrPaceSubscriptionChanged) {
		t.Fatalf("a missing plan was confirmed: %v", err)
	}
}

// The portal asks this about a change whose answer it never got.
func TestApplyPaceChangeConfirmNeverWrites(t *testing.T) {
	f := newPaceSubscriptionFixture(t)
	confirm := f.change
	confirm.Confirm = true
	if err := f.client.ApplyPaceChange(t.Context(), confirm, f.clock); !errors.Is(err, ErrPaceSubscriptionChanged) || f.updates != 0 {
		t.Fatalf("a change Stripe never got was confirmed or written: %v, %d updates", err, f.updates)
	}
	f.loseReply = true
	if err := f.client.ApplyPaceChange(t.Context(), f.change, f.clock); err == nil {
		t.Fatal("a lost response was treated as confirmed")
	}
	if err := f.client.ApplyPaceChange(t.Context(), confirm, f.clock); err != nil || f.updates != 1 {
		t.Fatalf("the change Stripe has was not confirmed: %v, %d updates", err, f.updates)
	}
}

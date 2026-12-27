package stripe

// cspell:ignore livemode

import (
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// billingStripe is a small Stripe with one test clock. It bills every
// subscription on the 1st, as the real one does. The flags make it bill wrongly.
type billingStripe struct {
	now, target                     int64
	advancing                       int
	deleted                         bool
	prices                          map[string]map[string]any
	subscriptions                   map[string]*billedSubscription
	requests                        []string
	noFirstInvoice, chargesAtOnce   bool
	billsTwice, unpaid, live, noVAT bool
	keepsEndedPace, ignoresUndo     bool
	refuse                          string
	refuseStatus                    int
}

type billedSubscription struct {
	items    []map[string]any
	metadata map[string]string
	invoices []map[string]any
	renewal  time.Time
}

func (s *billingStripe) invoice(id string, sub *billedSubscription, reason string, amount int64, at time.Time) {
	net := amount * 4 / 5
	if s.noVAT {
		net = amount
	}
	status, paid := "paid", amount
	if s.unpaid && amount > 0 {
		status, paid = "open", 0
	}
	sub.invoices = append([]map[string]any{{
		"id": id + "_" + strconv.Itoa(len(sub.invoices)), "status": status, "billing_reason": reason, "amount_paid": paid, "total": amount,
		"total_excluding_tax": net, "currency": "dkk", "created": at.Unix(), "livemode": s.live,
		"parent": map[string]any{"subscription_details": map[string]any{"subscription": strings.Replace(id, "in_", "sub_", 1)}},
	}}, sub.invoices...)
}

func (s *billingStripe) renew() {
	for id, sub := range s.subscriptions {
		for sub.renewal.Unix() <= s.now {
			var amount int64
			for _, item := range sub.items {
				amount += item["price"].(map[string]any)["unit_amount"].(int64)
			}
			s.invoice(strings.Replace(id, "sub_", "in_", 1), sub, "subscription_cycle", amount, sub.renewal)
			if s.billsTwice {
				s.invoice(strings.Replace(id, "sub_", "in_", 1), sub, "subscription_cycle", amount, sub.renewal)
			}
			sub.renewal = sub.renewal.AddDate(0, 1, 0)
		}
	}
}

func (s *billingStripe) render(id string) map[string]any {
	sub := s.subscriptions[id]
	items := make([]map[string]any, 0, len(sub.items))
	for _, item := range sub.items {
		item = maps.Clone(item)
		item["current_period_end"] = sub.renewal.Unix()
		items = append(items, item)
	}
	latest := ""
	if len(sub.invoices) > 0 {
		latest = sub.invoices[0]["id"].(string)
	}
	return map[string]any{
		"id": id, "status": "active", "currency": "dkk", "collection_method": "charge_automatically", "latest_invoice": latest, "livemode": false,
		"billing_cycle_anchor": 1, "automatic_tax": map[string]any{"enabled": false}, "metadata": sub.metadata, "items": map[string]any{"data": items},
	}
}

func (s *billingStripe) item(id string, form url.Values) map[string]any {
	var price map[string]any
	for _, candidate := range s.prices {
		if candidate["id"] == form.Get("items[0][price]") {
			price = candidate
		}
	}
	return map[string]any{"id": id, "quantity": 1, "price": price, "tax_rates": []TaxRate{{ID: form.Get("items[0][tax_rates][0]"), Active: true, Inclusive: true, Percentage: 25}}}
}

func (s *billingStripe) update(id string, form url.Values) {
	sub := s.subscriptions[id]
	if sub.metadata["portal_pace_change"] == form.Get("metadata[portal_pace_change]") {
		return
	}
	for key := range form {
		if name, ok := strings.CutPrefix(key, "metadata["); ok {
			sub.metadata[strings.TrimSuffix(name, "]")] = form.Get(key)
		}
	}
	if form.Get("items[0][deleted]") == "" {
		sub.items = append(sub.items, s.item("si_pace", form))
		if s.chargesAtOnce {
			s.invoice(strings.Replace(id, "sub_", "in_", 1), sub, "subscription_update", 100, time.Unix(s.now, 0))
		}
		return
	}
	undo := strings.HasSuffix(form.Get("metadata[portal_pace_change]"), "-undo")
	if undo && s.ignoresUndo || !undo && s.keepsEndedPace {
		return
	}
	sub.items = slices.DeleteFunc(sub.items, func(item map[string]any) bool { return item["id"] == form.Get("items[0][id]") })
}

func (s *billingStripe) answer(method, path string, form url.Values) any {
	const clocks, subscriptions = "/v1/test_helpers/test_clocks", "/v1/subscriptions"
	clock := func(status string) any {
		return map[string]any{"id": "clock_fixture", "status": status, "frozen_time": s.now, "livemode": false}
	}
	switch method + " " + path {
	case "GET /v1/tax_rates/txr_fixture":
		return map[string]any{"id": "txr_fixture", "active": true, "inclusive": true, "percentage": 25, "livemode": false}
	case "POST " + clocks:
		s.now, _ = strconv.ParseInt(form.Get("frozen_time"), 10, 64)
		return clock("ready")
	case "DELETE " + clocks + "/clock_fixture":
		s.deleted = true
		return map[string]any{"id": "clock_fixture", "deleted": true}
	case "POST " + clocks + "/clock_fixture/advance":
		s.target, _ = strconv.ParseInt(form.Get("frozen_time"), 10, 64)
		s.advancing = 2
		return clock("advancing")
	case "GET " + clocks + "/clock_fixture":
		if s.advancing--; s.advancing > 0 {
			return clock("advancing")
		}
		s.now = s.target
		s.renew()
		return clock("ready")
	case "GET /v1/prices":
		data := []any{}
		if price, ok := s.prices[form.Get("lookup_keys[]")]; ok {
			data = append(data, price)
		}
		return map[string]any{"data": data}
	case "POST /v1/prices":
		amount, _ := strconv.ParseInt(form.Get("unit_amount"), 10, 64)
		metadata := map[string]string{}
		for key := range form {
			if name, ok := strings.CutPrefix(key, "product_data[metadata]["); ok {
				metadata[strings.TrimSuffix(name, "]")] = form.Get(key)
			}
		}
		price := map[string]any{
			"id": "price_" + strconv.Itoa(len(s.prices)), "lookup_key": form.Get("lookup_key"), "active": true, "livemode": false, "currency": form.Get("currency"),
			"unit_amount": amount, "billing_scheme": "per_unit", "tax_behavior": "unspecified", "product": map[string]any{"metadata": metadata},
			"recurring": map[string]any{"interval": form.Get("recurring[interval]"), "interval_count": 1, "usage_type": "licensed"},
		}
		s.prices[form.Get("lookup_key")] = price
		return price
	case "POST /v1/customers":
		return map[string]any{"id": "cus_fixture"}
	case "POST " + subscriptions:
		id := "sub_" + strconv.Itoa(len(s.subscriptions))
		anchor, _ := strconv.ParseInt(form.Get("billing_cycle_anchor"), 10, 64)
		sub := &billedSubscription{renewal: time.Unix(anchor, 0).UTC(), metadata: map[string]string{"portal_order": form.Get("metadata[portal_order]")}}
		sub.items = []map[string]any{s.item("si_hosting", form)}
		s.subscriptions[id] = sub
		if !s.noFirstInvoice {
			s.invoice(strings.Replace(id, "sub_", "in_", 1), sub, "subscription_create", 0, time.Unix(s.now, 0))
		}
		return s.render(id)
	case "GET /v1/invoices":
		invoices := s.subscriptions[form.Get("subscription")].invoices
		if limit, _ := strconv.Atoi(form.Get("limit")); len(invoices) > limit {
			invoices = invoices[:limit]
		}
		return map[string]any{"data": invoices}
	}
	if id, ok := strings.CutPrefix(path, subscriptions+"/"); ok && s.subscriptions[id] != nil {
		if method == http.MethodPost {
			s.update(id, form)
		}
		return s.render(id)
	}
	for _, price := range s.prices {
		if path == "/v1/prices/"+price["id"].(string) {
			return price
		}
	}
	return nil
}

func checkBillingStripe(t *testing.T, s *billingStripe) error {
	t.Helper()
	if s.prices == nil {
		s.prices = map[string]map[string]any{}
	}
	s.subscriptions = map[string]*billedSubscription{}
	client, err := NewSandbox("rk_test_fixture", sandboxTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.stripe.com" || r.Header.Get("Authorization") != "Bearer rk_test_fixture" {
			t.Errorf("unexpected request to %s", r.URL.Host)
		}
		form := r.URL.Query()
		if r.Method == http.MethodPost {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				return nil, err
			}
			if form, err = url.ParseQuery(string(body)); err != nil {
				return nil, err
			}
		}
		request := r.Method + " " + r.URL.Path
		s.requests = append(s.requests, request)
		status, answer := http.StatusOK, s.answer(r.Method, r.URL.Path, form)
		if request == s.refuse {
			status, answer = s.refuseStatus, map[string]any{"error": map[string]any{"code": "fixture_code", "message": "private detail"}}
		}
		if answer == nil {
			t.Errorf("the check sent an unknown request: %s", request)
		}
		payload, err := json.Marshal(answer)
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(string(payload)))}, err
	}))
	if err != nil {
		t.Fatal(err)
	}
	return client.CheckSandboxPace(t.Context(), "txr_fixture", time.Millisecond)
}

func TestSandboxPaceCheckAcceptsTheAgreedBills(t *testing.T) {
	stripe := &billingStripe{}
	if err := checkBillingStripe(t, stripe); err != nil {
		t.Fatal(err)
	}
	if !stripe.deleted || len(stripe.subscriptions) != 3 {
		t.Fatalf("the check left its test clock or skipped a subscription: %d", len(stripe.subscriptions))
	}
	// A later check uses the same prices again.
	again := &billingStripe{prices: stripe.prices}
	if err := checkBillingStripe(t, again); err != nil || slices.Contains(again.requests, "POST /v1/prices") {
		t.Fatalf("the second check did not reuse the prices: %v", err)
	}
	// Without an invoice in the month of the order, only the first start is refused.
	if err := checkBillingStripe(t, &billingStripe{noFirstInvoice: true}); !errors.Is(err, ErrPaceFirstMonth) {
		t.Fatalf("a refused first month was not reported on its own: %v", err)
	}
}

func TestSandboxPaceCheckFindsWrongBilling(t *testing.T) {
	const advance = "GET /v1/test_helpers/test_clocks/clock_fixture"
	for name, tc := range map[string]struct {
		stripe *billingStripe
		want   string
	}{
		"a charge in the middle of a month":  {&billingStripe{chargesAtOnce: true}, "first renewal: the subscription has an extra charge"},
		"the same month charged twice":       {&billingStripe{billsTwice: true}, "first renewal"},
		"an unpaid renewal":                  {&billingStripe{unpaid: true}, "first renewal"},
		"a live invoice":                     {&billingStripe{live: true}, "first renewal"},
		"an invoice without VAT":             {&billingStripe{noVAT: true}, "first renewal"},
		"Pace stays after a withdrawal":      {&billingStripe{ignoresUndo: true}, "withdrawal"},
		"Pace stays after its end":           {&billingStripe{keepsEndedPace: true}, "ending"},
		"no permission for customers":        {&billingStripe{refuse: "POST /v1/customers", refuseStatus: 403}, "customer: the key is not permitted"},
		"no permission for subscriptions":    {&billingStripe{refuse: "POST /v1/subscriptions", refuseStatus: 403}, "subscription: the key is not permitted"},
		"Stripe fails while the clock moves": {&billingStripe{refuse: advance, refuseStatus: 500}, "first renewal"},
	} {
		t.Run(name, func(t *testing.T) {
			err := checkBillingStripe(t, tc.stripe)
			if err == nil || !strings.HasPrefix(err.Error(), tc.want) || strings.Contains(err.Error(), "private") {
				t.Fatalf("wrong billing was reported as %v, want %q", err, tc.want)
			}
			if !tc.stripe.deleted {
				t.Fatal("the check left its test clock behind")
			}
		})
	}
	t.Run("no permission for test clocks", func(t *testing.T) {
		stripe := &billingStripe{refuse: "POST /v1/test_helpers/test_clocks", refuseStatus: 403}
		err := checkBillingStripe(t, stripe)
		if err == nil || err.Error() != "test clock: the key is not permitted: stripe: status 403 fixture_code" || len(stripe.subscriptions) != 0 {
			t.Fatalf("a missing permission was not named: %v", err)
		}
	})
}

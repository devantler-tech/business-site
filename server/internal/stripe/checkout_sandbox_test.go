package stripe_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/identity"
	"github.com/devantler-tech/business-site/server/internal/stripe"
)

const rate = "txr_fixture"

var ordered = time.Date(2027, 1, 12, 12, 0, 0, 0, time.UTC)

// checkoutStripe only knows the API calls needed for unpaid pages. It computes
// its answers from the submitted form and keeps at most one open page.
type checkoutStripe struct {
	t         *testing.T
	keys      map[string]bool
	calls     map[string]int
	change    func(string, map[string]any) int
	page      map[string]any
	forms     []url.Values
	footer    string
	loseReply bool
	lostKey   string
}

func (s *checkoutStripe) RoundTrip(r *http.Request) (*http.Response, error) {
	t := s.t
	if r.URL.Scheme != "https" || r.URL.Host != "api.stripe.com" || r.Header.Get("Authorization") != "Bearer rk_test_fixture" {
		t.Fatal("unexpected sandbox destination or key")
	}
	if deadline, ok := r.Context().Deadline(); !ok || time.Until(deadline) > 90*time.Second || r.Context().Err() != nil {
		t.Fatal("expired or unbounded provider request")
	}
	if r.Method == http.MethodPost {
		key := r.Header.Get("Idempotency-Key")
		if key != "" && key == s.lostKey && r.URL.Path == "/v1/checkout/sessions" {
			s.lostKey = ""
			return s.reply(http.StatusOK, s.page)
		}
		if key == "" || s.keys[key] || r.ParseForm() != nil {
			t.Fatal("missing or reused key, or unreadable form")
		}
		s.keys[key] = true
	}
	var step string
	body := map[string]any{"livemode": false}
	switch r.Method + " " + r.URL.Path {
	case "GET /v1/tax_rates/" + rate:
		step = "rate"
		body["id"], body["active"], body["inclusive"], body["percentage"] = rate, true, true, 25
	case "GET /v1/customers":
		step = "lookup"
		if r.URL.Query().Get("email") != "checkout@example.com" {
			t.Fatal("unexpected customer lookup")
		}
		body["data"] = []any{}
		body["has_more"] = false
	case "POST /v1/customers":
		step = "customer"
		f := r.PostForm
		s.footer = f.Get("invoice_settings[footer]")
		if f.Get("tax_exempt") != "reverse" || f.Get("address[country]") != "DE" || f.Get("email") != "checkout@example.com" ||
			f.Get("tax_id_data[0][type]") != "eu_vat" || f.Get("tax_id_data[0][value]") != "DE000000000" ||
			!strings.Contains(s.footer, "Reverse charge") || !strings.Contains(s.footer, "DE000000000") {
			t.Fatal("missing reverse charge details")
		}
		body["id"], body["tax_exempt"] = "cus_fixture", "reverse"
	case "POST /v1/checkout/sessions":
		step = "create"
		if s.page != nil {
			t.Fatal("opened another page before attempting to close the last one")
		}
		body = s.open(r.PostForm)
	case "GET /v1/checkout/sessions/" + s.id():
		step = "read"
		body = maps.Clone(s.page)
		catalogue := s.forms[len(s.forms)-1].Has("line_items[0][price_data][product]")
		expanded := r.URL.Query().Get("expand[]") == "line_items"
		if expanded != (body["mode"] == "subscription" || catalogue) {
			t.Fatal("unexpected line item expansion")
		}
	case "POST /v1/checkout/sessions/" + s.id() + "/expire":
		step = "close"
		body["id"], body["status"] = s.id(), "expired"
		s.page = nil
	default:
		t.Fatal("unexpected provider operation")
	}
	s.calls[step]++
	status := http.StatusOK
	if s.change != nil {
		status = s.change(step, body)
	}
	if status != http.StatusOK {
		body = map[string]any{"error": map[string]string{"code": "cus_fixture", "message": "rk_test_fixture https://checkout.stripe.com/private"}}
	} else if step == "create" {
		s.page = maps.Clone(body)
		if s.loseReply {
			s.loseReply = false
			s.lostKey = r.Header.Get("Idempotency-Key")
			return nil, io.ErrUnexpectedEOF
		}
	}
	return s.reply(status, body)
}

func (s *checkoutStripe) reply(status int, body map[string]any) (*http.Response, error) {
	data, err := json.Marshal(body)
	if err != nil {
		s.t.Fatal(err)
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(data))}, nil
}

func (s *checkoutStripe) id() string {
	id, _ := s.page["id"].(string)
	return id
}

func (s *checkoutStripe) open(f url.Values) map[string]any {
	s.forms = append(s.forms, f)
	monthly := f.Get("mode") == "subscription"
	reverse := f.Has("customer")
	ref := f.Get("client_reference_id")
	metadata := "metadata[portal_order]"
	if monthly {
		metadata = "subscription_data[metadata][portal_order]"
		anchor := time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)
		if f.Get("subscription_data[billing_cycle_anchor]") != strconv.FormatInt(anchor.Unix(), 10) || f.Get("subscription_data[proration_behavior]") != "none" {
			s.t.Fatal("wrong billing anchor or proration")
		}
	} else if f.Get("mode") != "payment" || f.Get("invoice_creation[enabled]") != "true" {
		s.t.Fatal("missing one-time invoice")
	}
	if ref == "" || f.Get(metadata) != ref || f.Get("success_url") == "" || f.Get("cancel_url") == "" {
		s.t.Fatal("missing order details")
	}
	if reverse {
		if f.Get("customer") != "cus_fixture" || f.Has("customer_email") || f.Has("tax_id_collection[enabled]") ||
			(!monthly && f.Get("invoice_creation[invoice_data][footer]") != s.footer) {
			s.t.Fatal("wrong customer or invoice footer")
		}
	} else if f.Get("customer_email") != "checkout@example.com" {
		s.t.Fatal("unexpected payment email")
	}
	var due int64
	var items []any
	for i := 0; ; i++ {
		line := fmt.Sprintf("line_items[%d]", i)
		price := line + "[price_data]"
		if !f.Has(line + "[quantity]") {
			break
		}
		amount, err := strconv.ParseInt(f.Get(price+"[unit_amount]"), 10, 64)
		if err != nil || amount <= 0 || f.Get(price+"[currency]") != "dkk" || f.Get(line+"[quantity]") != "1" ||
			(f.Get(price+"[recurring][interval]") == "month") != monthly ||
			(reverse && f.Has(line+"[tax_rates][0]")) || (!reverse && f.Get(line+"[tax_rates][0]") != rate) {
			s.t.Fatal("wrong price, interval or tax")
		}
		priceData := map[string]any{"currency": "dkk", "unit_amount": amount}
		if product := f.Get(price + "[product]"); product != "" {
			priceData["product"] = product
		}
		items = append(items, map[string]any{"quantity": 1, "price": priceData})
		if !monthly {
			due += amount
		}
	}
	return map[string]any{
		"id": fmt.Sprintf("cs_test_%d", len(s.forms)), "url": "https://checkout.stripe.com/private",
		"status": "open", "livemode": false, "mode": f.Get("mode"), "client_reference_id": ref,
		"currency": "dkk", "amount_total": due, "line_items": map[string]any{"has_more": false, "data": items},
	}
}

func fakeCheckout(t *testing.T) *checkoutStripe {
	return &checkoutStripe{t: t, keys: map[string]bool{}, calls: map[string]int{}}
}

func (s *checkoutStripe) run(ctx context.Context) error {
	orders, err := identity.SandboxCheckoutOrders(rate, ordered)
	if err != nil {
		s.t.Fatal(err)
	}
	return s.runOrders(ctx, orders)
}

func (s *checkoutStripe) runOrders(ctx context.Context, orders []stripe.SandboxOrder) error {
	c, err := stripe.NewSandbox("rk_test_fixture", s)
	if err != nil {
		s.t.Fatal(err)
	}
	err = c.CheckSandboxCheckout(ctx, rate, orders)
	if s.page != nil {
		s.t.Fatal("an open page was abandoned")
	}
	if err != nil && strings.ContainsAny(err.Error(), "/_") {
		s.t.Fatal("provider details in diagnostic")
	}
	return err
}

func TestSandboxCheckout(t *testing.T) {
	s := fakeCheckout(t)
	for range 2 {
		if err := s.run(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if s.calls["customer"] != 2 || s.calls["read"] != len(s.forms) || s.calls["close"] != len(s.forms) {
		t.Fatal("expected one customer per run and every page read and closed")
	}
	seen := map[string]bool{}
	for _, f := range s.forms {
		buyer := "private"
		if f.Has("customer") {
			buyer = "company"
			want := map[string]string{"payment": "480000", "subscription": "24000"}
			if f.Get("line_items[0][price_data][unit_amount]") != want[f.Get("mode")] {
				t.Fatal("Danish VAT was not removed")
			}
		} else if f.Get("tax_id_collection[enabled]") == "true" {
			buyer = "business"
		}
		seen[buyer+" "+f.Get("locale")+" "+f.Get("mode")] = true
	}
	for _, buyer := range []string{"private da", "business en", "company en"} {
		for _, mode := range []string{"payment", "subscription"} {
			if !seen[buyer+" "+mode] {
				t.Errorf("missing %s %s", buyer, mode)
			}
		}
	}
}

func TestSandboxCheckoutCatalogue(t *testing.T) {
	const product = "prod_fixture"
	const amount = 456700
	page := stripe.Checkout{
		Mode: "payment", TaxRate: rate, ClientReference: "catalogue", CustomerEmail: "checkout@example.com",
		SuccessURL: "https://portal.invalid/ok", CancelURL: "https://portal.invalid/back",
		Metadata: map[string]string{"portal_order": "catalogue"},
		Lines:    []stripe.Line{{AmountMinor: amount, ProductID: product}},
	}
	for _, test := range []struct {
		name, field string
		value       any
	}{
		{name: "matches"},
		{"wrong product", "product", "prod_other"},
		{"wrong currency", "currency", "eur"},
		{"wrong unit amount", "unit_amount", amount - 1},
		{"wrong quantity", "quantity", 2},
		{"truncated lines", "has_more", true},
		{"missing pagination", "has_more", nil},
		{"missing items", "data", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := fakeCheckout(t)
			s.change = func(step string, body map[string]any) int {
				if step == "read" && test.field != "" {
					items := body["line_items"].(map[string]any)
					item := items["data"].([]any)[0].(map[string]any)
					switch test.field {
					case "has_more", "data":
						items[test.field] = test.value
					case "quantity":
						item[test.field] = test.value
					default:
						item["price"].(map[string]any)[test.field] = test.value
					}
				}
				return http.StatusOK
			}
			err := s.runOrders(t.Context(), []stripe.SandboxOrder{{Name: "catalogue", Pages: []stripe.Checkout{page}}})
			if test.field == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "read: ") {
				t.Fatalf("expected a read failure, got %v", err)
			}
			if s.calls["create"] != 1 || s.calls["read"] != 1 || s.calls["close"] != 1 {
				t.Fatal("expected the page to be created, read and closed")
			}
			f := s.forms[0]
			const price = "line_items[0][price_data]"
			if f.Get(price+"[product]") != product || f.Get(price+"[unit_amount]") != strconv.Itoa(amount) {
				t.Fatal("wrong catalogue product or order amount")
			}
			for field := range f {
				if strings.HasPrefix(field, price+"[product_data]") {
					t.Fatal("unexpected inline product data")
				}
			}
		})
	}
}

func TestSandboxCheckoutRefusals(t *testing.T) {
	t.Run("customer lookup", func(t *testing.T) {
		s := fakeCheckout(t)
		s.change = func(step string, _ map[string]any) int {
			if step == "lookup" {
				return 403
			}
			return 200
		}
		if err := s.run(t.Context()); err == nil || !strings.Contains(err.Error(), "customer") || s.calls["customer"] != 0 {
			t.Fatal("the customer lookup refusal was lost")
		}
	})
	s := fakeCheckout(t)
	s.change = func(step string, _ map[string]any) int {
		if s.calls[step] == 1 {
			switch step {
			case "rate", "read":
				return 401
			case "create", "close", "customer":
				return 403
			}
		}
		return 200
	}
	err := s.run(t.Context())
	for _, want := range []string{"tax rate", "private payment: create", "private subscription: read", "private subscription: close", "EU company customer", "401", "403"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("missing failure for %s", want)
		}
	}
	if s.calls["read"] < 3 || s.calls["close"] != s.calls["create"]-1 {
		t.Error("did not continue after a refusal")
	}
}

func TestSandboxCheckoutRejectsWrongReplies(t *testing.T) {
	t.Run("lost create reply", func(t *testing.T) {
		s := fakeCheckout(t)
		s.loseReply = true
		if err := s.run(t.Context()); err == nil || !strings.Contains(err.Error(), "create") || s.calls["create"] != s.calls["close"] {
			t.Fatal("failed to report the lost reply or to recover the page for cleanup")
		}
	})
	t.Run("wrong monthly price", func(t *testing.T) {
		s := fakeCheckout(t)
		s.change = func(step string, body map[string]any) int {
			if step == "read" && body["mode"] == "subscription" {
				items := body["line_items"].(map[string]any)["data"].([]any)
				items[0].(map[string]any)["price"].(map[string]any)["unit_amount"] = 1
			}
			return 200
		}
		if err := s.run(t.Context()); err == nil || !strings.Contains(err.Error(), "monthly amount") {
			t.Fatal("ignored wrong recurring price")
		}
	})
	for _, test := range []struct {
		step, field string
		value       any
	}{
		{"create", "livemode", true}, {"create", "url", "invalid"}, {"customer", "livemode", true},
		{"read", "amount_total", 1}, {"read", "amount_total", nil},
		{"read", "livemode", true}, {"read", "livemode", nil}, {"read", "currency", "eur"},
		{"read", "mode", "other"}, {"read", "client_reference_id", "other"},
		{"read", "id", "cs_test_other"}, {"read", "status", "complete"},
		{"read", "line_items", nil}, {"close", "status", "open"}, {"close", "livemode", true},
	} {
		t.Run(test.step+" "+test.field, func(t *testing.T) {
			s := fakeCheckout(t)
			s.change = func(step string, body map[string]any) int {
				if step == test.step {
					body[test.field] = test.value
				}
				return 200
			}
			err := s.run(t.Context())
			if err == nil || !strings.Contains(err.Error(), test.step) || s.calls["close"] != s.calls["create"] {
				t.Fatal("accepted a wrong answer or missed cleanup")
			}
		})
	}
}

func TestSandboxCheckoutCancelled(t *testing.T) {
	for _, during := range []string{"create", "read", "close"} {
		t.Run(during, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s := fakeCheckout(t)
			s.change = func(step string, _ map[string]any) int {
				if step == during {
					cancel()
				}
				return 200
			}
			if !errors.Is(s.run(ctx), context.Canceled) || s.calls["create"] != 1 || s.calls["close"] != 1 {
				t.Fatal("cancellation did not stop after closing the open page")
			}
		})
	}
}

package stripe

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// fixtureClient is a client whose Stripe is the given handler.
func fixtureClient(t *testing.T, stripe http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(stripe)
	t.Cleanup(server.Close)
	c, err := New(server.URL, "rk_test_fixture", server.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Only this order's own reverse charge customer is reused, and a failed lookup never stops a payment.
func TestReverseChargeCustomerIsReused(t *testing.T) {
	for name, test := range map[string]struct {
		list string
		want string
	}{
		"the order's customer": {`{"data":[{"id":"cus_other","tax_exempt":"reverse","metadata":{"portal_order":"other"}},{"id":"cus_mine","tax_exempt":"reverse","metadata":{"portal_order":"order"}}]}`, "/v1/customers/cus_mine"},
		"another order":        {`{"data":[{"id":"cus_other","tax_exempt":"reverse","metadata":{"portal_order":"other"}}]}`, "/v1/customers"},
		"a taxed customer":     {`{"data":[{"id":"cus_mine","tax_exempt":"none","metadata":{"portal_order":"order"}}]}`, "/v1/customers"},
		"no answer":            {"", "/v1/customers"},
	} {
		t.Run(name, func(t *testing.T) {
			var saved string
			c := fixtureClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					if r.URL.Path != "/v1/customers" || r.URL.Query().Get("email") != "client@example.invalid" {
						t.Errorf("looked up %s", r.URL)
					}
					if test.list == "" {
						w.WriteHeader(http.StatusForbidden)
					}
					_, _ = w.Write([]byte(test.list))
					return
				}
				saved = r.URL.Path
				id := "cus_new"
				if saved != "/v1/customers" {
					id = "cus_mine"
				}
				_, _ = w.Write([]byte(`{"id":"` + id + `","tax_exempt":"reverse"}`))
			})
			customer := ReverseChargeCustomer{Name: "Fictional GmbH", Email: "client@example.invalid", Country: "DE", VATNumber: "DE123456789", Metadata: map[string]string{"portal_order": "order"}}
			if _, err := c.SaveReverseChargeCustomer(t.Context(), "k", "", customer); err != nil || saved != test.want {
				t.Errorf("saved at %s, want %s: %v", saved, test.want, err)
			}
		})
	}
}

func TestReverseChargeCustomerAndCheckout(t *testing.T) {
	var form url.Values
	var path string
	answer := `{"id":"cus_1","tax_exempt":"reverse"}`
	c := fixtureClient(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		form, path = r.PostForm, r.URL.Path
		_, _ = w.Write([]byte(answer))
	})
	customer := ReverseChargeCustomer{Name: "Fictional GmbH", Country: "DE", VATNumber: "DE123456789", Footer: "Reverse charge", Locale: "en"}
	id, err := c.SaveReverseChargeCustomer(t.Context(), "k", "", customer)
	if err != nil || id != "cus_1" || path != "/v1/customers" {
		t.Fatalf("created %q at %s: %v", id, path, err)
	}
	for field, want := range map[string]string{"tax_exempt": "reverse", "tax_id_data[0][type]": "eu_vat", "tax_id_data[0][value]": "DE123456789", "invoice_settings[footer]": "Reverse charge"} {
		if form.Get(field) != want {
			t.Errorf("%s=%q, want %q", field, form.Get(field), want)
		}
	}
	for _, answer = range []string{`{"id":"cus_1","tax_exempt":"none"}`, `{"id":"other","tax_exempt":"reverse"}`} {
		if _, err := c.SaveReverseChargeCustomer(t.Context(), "k", "", customer); err == nil {
			t.Errorf("%s was accepted", answer)
		}
	}
	if _, err := c.SaveReverseChargeCustomer(t.Context(), "k", "", ReverseChargeCustomer{Name: "x", Country: "DE"}); err == nil {
		t.Error("a customer without a VAT number was accepted")
	}
	answer = `{"id":"cus_1","tax_exempt":"reverse"}`
	if id, err := c.SaveReverseChargeCustomer(t.Context(), "k", "cus_1", customer); err != nil || id != "cus_1" || path != "/v1/customers/cus_1" || form.Has("tax_id_data[0][value]") {
		t.Errorf("updated %q at %s: %v", id, path, err)
	}
	for _, id := range []string{"cus_2", "../other"} {
		if _, err := c.SaveReverseChargeCustomer(t.Context(), "k", id, customer); err == nil {
			t.Errorf("customer %q was accepted", id)
		}
	}
	lines := []Line{{Name: "Website", AmountMinor: 300000}}
	answer = `{"id":"cs_test_1","url":"https://checkout.stripe.com/c/pay/cs_test_1","mode":"payment","status":"open","expires_at":1}`
	if _, err := c.CreateCheckout(t.Context(), "k", Checkout{Mode: "payment", Customer: "cus_1", InvoiceFooter: "Reverse charge", Lines: lines}); err != nil {
		t.Fatal(err)
	}
	if form.Get("customer") != "cus_1" || form.Get("invoice_creation[invoice_data][footer]") != "Reverse charge" || form.Has("line_items[0][tax_rates][0]") || form.Has("tax_id_collection[enabled]") {
		t.Errorf("the reverse charge checkout is %v", form)
	}
	for name, bad := range map[string]Checkout{
		"a tax rate":     {Mode: "payment", Customer: "cus_1", TaxRate: "txr_moms25", Lines: lines},
		"an email":       {Mode: "payment", Customer: "cus_1", CustomerEmail: "client@example.invalid", Lines: lines},
		"no customer ID": {Mode: "payment", Customer: "other", Lines: lines},
		"no VAT at all":  {Mode: "payment", Lines: lines},
	} {
		if _, err := c.CreateCheckout(t.Context(), "k", bad); err == nil {
			t.Errorf("a checkout with %s was accepted", name)
		}
	}
}

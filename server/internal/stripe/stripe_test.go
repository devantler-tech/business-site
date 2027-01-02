package stripe

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/stripe/fixture"
)

func TestSignatureVerification(t *testing.T) {
	payload := []byte(`{"id":"evt_1","type":"checkout.session.completed"}`)
	now := time.Unix(1_800_000_000, 0)
	good := fixture.Sign(payload, "whsec_fixture", now)
	if err := VerifySignature(payload, good, "whsec_fixture", now.Add(time.Minute)); err != nil {
		t.Fatal("genuine signature refused", err)
	}
	if err := VerifySignature(payload, "v1=00,"+good, "whsec_fixture", now); err != nil {
		t.Fatal("a second, valid v1 entry was not accepted", err)
	}
	for name, tc := range map[string]struct {
		payload        []byte
		header, secret string
		at             time.Time
	}{
		"changed payload": {[]byte(`{"id":"evt_2"}`), good, "whsec_fixture", now},
		"wrong secret":    {payload, good, "whsec_other", now},
		"empty secret":    {payload, good, "", now},
		"too old":         {payload, good, "whsec_fixture", now.Add(6 * time.Minute)},
		"from the future": {payload, good, "whsec_fixture", now.Add(-6 * time.Minute)},
		"no v1":           {payload, strings.Split(good, ",")[0], "whsec_fixture", now},
		"no timestamp":    {payload, strings.Split(good, ",")[1], "whsec_fixture", now},
		"v0 only":         {payload, strings.Replace(good, "v1=", "v0=", 1), "whsec_fixture", now},
		"not hex":         {payload, strings.Split(good, ",")[0] + ",v1=zz", "whsec_fixture", now},
	} {
		if err := VerifySignature(tc.payload, tc.header, tc.secret, tc.at); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestListChargeRefundsReadsEachPage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if r.Method != http.MethodGet || r.URL.Path != "/v1/refunds" || query.Get("charge") != "ch_fixture" || query.Get("limit") != "100" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch query.Get("starting_after") {
		case "":
			_, _ = w.Write([]byte(`{"data":[{"id":"re_failed","charge":"ch_fixture","amount":100,"status":"failed"}],"has_more":true}`))
		case "re_failed":
			_, _ = w.Write([]byte(`{"data":[{"id":"re_paid","charge":"ch_fixture","amount":200,"status":"succeeded"}],"has_more":false}`))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(server.Close)
	c, err := New(server.URL, "rk_test_fixture", server.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	refunds, err := c.ListChargeRefunds(t.Context(), "ch_fixture")
	if err != nil || len(refunds) != 2 || refunds[0].Status != "failed" || refunds[1].Status != "succeeded" {
		t.Fatalf("refunds = %+v, error = %v", refunds, err)
	}
}

func TestCheckoutRequestShape(t *testing.T) {
	var form url.Values
	var headers http.Header
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers = r.Header.Clone()
		_ = r.ParseForm()
		form = r.PostForm
		if r.PostForm.Get("mode") == "payment" && r.PostForm.Get("line_items[0][price_data][unit_amount]") == "1" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"type":"invalid_request_error","code":"amount_too_small","message":"private"}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "cs_test_1", "url": "https://checkout.stripe.com/c/pay/cs_test_1", "mode": r.PostForm.Get("mode"), "status": "open", "expires_at": 1})
	}))
	defer server.Close()
	c, err := New(server.URL, "rk_test_fixture", server.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	anchor := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	s, err := c.CreateCheckout(t.Context(), "portal-X-checkout-1", Checkout{Mode: "subscription", TaxRate: "txr_moms25", ClientReference: "ORDER", SuccessURL: "https://portal.invalid/ok", CancelURL: "https://portal.invalid/back", Locale: "da", BillingCycleAnchor: anchor, Metadata: map[string]string{"portal_order": "ORDER"},
		Lines: []Line{{Name: "Hosting", AmountMinor: 12500, Monthly: true}}})
	if err != nil || s.ID != "cs_test_1" {
		t.Fatal("checkout failed", err)
	}
	if headers.Get("Authorization") != "Bearer rk_test_fixture" || headers.Get("Idempotency-Key") != "portal-X-checkout-1" || headers.Get("Stripe-Version") != APIVersion {
		t.Fatal("key, idempotency key or API version not sent")
	}
	for field, want := range map[string]string{
		"mode": "subscription", "line_items[0][price_data][unit_amount]": "12500", "line_items[0][price_data][recurring][interval]": "month",
		"line_items[0][price_data][currency]": "dkk", "subscription_data[billing_cycle_anchor]": "1796083200",
		"subscription_data[proration_behavior]": "none", "subscription_data[metadata][portal_order]": "ORDER", "client_reference_id": "ORDER",
		"line_items[0][tax_rates][0]": "txr_moms25", "billing_address_collection": "required", "tax_id_collection[enabled]": "true",
	} {
		if form.Get(field) != want {
			t.Errorf("%s=%q, want %q", field, form.Get(field), want)
		}
	}
	for field := range form {
		if strings.HasPrefix(field, "payment_method_types") || strings.HasPrefix(field, "line_items[1]") || strings.HasPrefix(field, "invoice_creation") {
			t.Errorf("unexpected field %s", field)
		}
	}
	if _, err := c.CreateCheckout(t.Context(), "k", Checkout{Mode: "payment", TaxRate: "txr_moms25", Lines: []Line{{Name: "x", AmountMinor: 1}}}); err == nil || strings.Contains(err.Error(), "private") || !strings.Contains(err.Error(), "amount_too_small") {
		t.Fatalf("refusal lost its code or leaked text: %v", err)
	}
	// A one-off payment asks Stripe for a paid invoice showing amounts without VAT.
	if _, err := c.CreateCheckout(t.Context(), "k2", Checkout{Mode: "payment", TaxRate: "txr_moms25", Lines: []Line{{Name: "Website", AmountMinor: 375000}}}); err != nil {
		t.Fatal(err)
	}
	for field, want := range map[string]string{
		"invoice_creation[enabled]": "true", "invoice_creation[invoice_data][rendering_options][amount_tax_display]": "exclude_tax",
		"line_items[0][tax_rates][0]": "txr_moms25", "line_items[0][price_data][unit_amount]": "375000",
		"billing_address_collection": "required", "tax_id_collection[enabled]": "true",
	} {
		if form.Get(field) != want {
			t.Errorf("payment %s=%q, want %q", field, form.Get(field), want)
		}
	}
	for name, bad := range map[string]Checkout{
		"monthly in payment mode":       {Mode: "payment", TaxRate: "txr_moms25", Lines: []Line{{Name: "x", AmountMinor: 100, Monthly: true}}},
		"no monthly in subscription":    {Mode: "subscription", TaxRate: "txr_moms25", BillingCycleAnchor: anchor, Lines: []Line{{Name: "x", AmountMinor: 100}}},
		"one-time line in subscription": {Mode: "subscription", TaxRate: "txr_moms25", BillingCycleAnchor: anchor, Lines: []Line{{Name: "x", AmountMinor: 100}, {Name: "y", AmountMinor: 100, Monthly: true}}},
		"subscription without anchor":   {Mode: "subscription", TaxRate: "txr_moms25", Lines: []Line{{Name: "x", AmountMinor: 100, Monthly: true}}},
		"zero amount":                   {Mode: "payment", TaxRate: "txr_moms25", Lines: []Line{{Name: "x"}}},
		"no lines":                      {Mode: "payment", TaxRate: "txr_moms25"},
		"no tax rate":                   {Mode: "payment", Lines: []Line{{Name: "x", AmountMinor: 100}}},
		"not a tax rate":                {Mode: "payment", TaxRate: "moms25", Lines: []Line{{Name: "x", AmountMinor: 100}}},
	} {
		if _, err := c.CreateCheckout(t.Context(), "k", bad); err == nil {
			t.Errorf("%s was sent", name)
		}
	}
}

func TestInvoiceSubscriptionInBothShapes(t *testing.T) {
	var current, legacy Invoice
	if err := json.Unmarshal([]byte(`{"id":"in_1","parent":{"subscription_details":{"subscription":"sub_new"}}}`), &current); err != nil || current.SubscriptionID() != "sub_new" {
		t.Fatal("current shape not read", err)
	}
	if err := json.Unmarshal([]byte(`{"id":"in_2","subscription":"sub_old"}`), &legacy); err != nil || legacy.SubscriptionID() != "sub_old" {
		t.Fatal("legacy shape not read", err)
	}
}

func TestGetTaxRate(t *testing.T) {
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		id := strings.TrimPrefix(r.URL.Path, "/v1/tax_rates/")
		if id == "txr_other" {
			id = "txr_swapped"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "active": true, "inclusive": true, "percentage": 25.0, "country": "DK"})
	}))
	defer server.Close()
	c, err := New(server.URL, "rk_test_fixture", server.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.GetTaxRate(t.Context(), "txr_moms25")
	if err != nil || r != (TaxRate{ID: "txr_moms25", Active: true, Inclusive: true, Percentage: 25}) {
		t.Fatalf("tax rate read as %+v: %v", r, err)
	}
	if _, err := c.GetTaxRate(t.Context(), "txr_other"); err == nil {
		t.Fatal("a reply for another tax rate was accepted")
	}
	if _, err := c.GetTaxRate(t.Context(), "../charges"); err == nil || len(paths) != 2 || paths[0] != "GET /v1/tax_rates/txr_moms25" {
		t.Fatalf("an invalid ID was sent or the path differs: %v", paths)
	}
}

func TestInvoicePDFComesOnlyFromStripeWithoutTheKey(t *testing.T) {
	var requests, refusedRequests atomic.Int32
	refused := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		refusedRequests.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer refused.Close()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Authorization") != "" && !strings.HasPrefix(r.URL.Path, "/v1/") {
			t.Error("the API key was sent with a file request")
		}
		switch r.URL.Path {
		case "/v1/checkout/sessions/cs_test_paid":
			_, _ = w.Write([]byte(`{"id":"cs_test_paid","invoice":"in_paid"}`))
		case "/v1/checkout/sessions/cs_test_none":
			_, _ = w.Write([]byte(`{"id":"cs_test_none","invoice":null}`))
		case "/file":
			_, _ = w.Write([]byte("%PDF-1.4 fictional"))
		case "/moved":
			http.Redirect(w, r, "/file", http.StatusFound)
		case "/two-hops":
			http.Redirect(w, r, "/moved", http.StatusFound)
		case "/three-hops":
			http.Redirect(w, r, "/two-hops", http.StatusFound)
		case "/beyond-limit":
			http.Redirect(w, r, "/three-hops", http.StatusFound)
		case "/away":
			http.Redirect(w, r, refused.URL+"/file", http.StatusFound)
		case "/stored":
			http.Redirect(w, r, "https://stripe-upload-api.s3.us-west-1.amazonaws.com/file", http.StatusFound)
		case "/stored-open":
			http.Redirect(w, r, "http://stripe-upload-api.s3.us-west-1.amazonaws.com/file", http.StatusFound)
		case "/stored-port":
			http.Redirect(w, r, "https://stripe-upload-api.s3.us-west-1.amazonaws.com:8443/file", http.StatusFound)
		case "/other-store":
			http.Redirect(w, r, "https://someone-else.s3.us-west-1.amazonaws.com/file", http.StatusFound)
		case "/page":
			_, _ = w.Write([]byte("<html></html>"))
		case "/large":
			_, _ = w.Write([]byte("%PDF-" + strings.Repeat("x", maxInvoicePDF)))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	// Requests to Amazon's storage end up at the test server, so only the portal's own rule
	// can refuse them.
	storage := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Referer") != "" {
			t.Error("the invoice link was passed on to the next host")
		}
		if strings.HasSuffix(r.URL.Hostname(), ".amazonaws.com") {
			r = r.Clone(r.Context())
			r.URL.Scheme, r.URL.Host, r.Host = "http", strings.TrimPrefix(server.URL, "http://"), ""
		}
		return server.Client().Transport.RoundTrip(r)
	})
	c, err := New(server.URL, "rk_test_fixture", storage)
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]struct {
		err      error
		requests int32
	}{
		"/file":         {nil, 1},
		"/moved":        {nil, 2},
		"/three-hops":   {nil, 4},
		"/beyond-limit": {FileError("redirect limit reached"), 4},
		"/away":         {FileError("redirect destination refused"), 1},
		"/stored":       {nil, 2},
		"/stored-open":  {FileError("redirect destination refused"), 1},
		"/stored-port":  {FileError("redirect destination refused"), 1},
		"/other-store":  {FileError("redirect destination refused"), 1},
		"/page":         {FileError("invalid"), 1},
		"/large":        {FileError("invalid"), 1},
		"/gone":         {FileError("refused"), 1},
	} {
		before := requests.Load()
		data, err := c.InvoicePDF(t.Context(), Invoice{PDF: server.URL + path})
		if err != want.err || (want.err == nil && string(data) != "%PDF-1.4 fictional") || (want.err != nil && len(data) != 0) {
			t.Errorf("%s: %v, want %v", path, err, want.err)
		}
		if got := requests.Load() - before; got != want.requests {
			t.Errorf("%s: sent %d requests, want %d", path, got, want.requests)
		}
	}
	if got := refusedRequests.Load(); got != 0 {
		t.Errorf("sent %d requests to the disallowed destination", got)
	}
	for _, link := range []string{"", "https://pay.stripe.com.example.invalid/x", "http://pay.stripe.com/x", "https://user@pay.stripe.com/x", "https://stripe-upload-api.s3.us-west-1.amazonaws.com/x"} {
		if _, err := c.InvoicePDF(t.Context(), Invoice{PDF: link}); err == nil || OwnURL(link) {
			t.Errorf("%q was accepted", link)
		}
	}
	if !OwnURL("https://pay.stripe.com/invoice/x/pdf") {
		t.Error("Stripe's own link was refused")
	}
	if id, err := c.CheckoutInvoice(t.Context(), "cs_test_paid"); err != nil || id != "in_paid" {
		t.Fatalf("the invoice was read as %q: %v", id, err)
	}
	for _, session := range []string{"cs_test_none", "../invoices"} {
		if _, err := c.CheckoutInvoice(t.Context(), session); err == nil {
			t.Errorf("%s has an invoice", session)
		}
	}
}

func TestExpireCheckoutClosesOnlyAnOpenSession(t *testing.T) {
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/v1/checkout/sessions/cs_test_open/expire":
			_, _ = w.Write([]byte(`{"id":"cs_test_open","status":"expired"}`))
		case "/v1/checkout/sessions/cs_test_other/expire":
			_, _ = w.Write([]byte(`{"id":"cs_test_open","status":"expired"}`))
		case "/v1/checkout/sessions/cs_test_still/expire":
			_, _ = w.Write([]byte(`{"id":"cs_test_still","status":"open"}`))
		default: // Stripe refuses a session that is already paid
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	c, err := New(server.URL, "rk_test_fixture", server.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.ExpireCheckout(t.Context(), "cs_test_open"); err != nil || strings.Join(paths, ",") != "POST /v1/checkout/sessions/cs_test_open/expire" {
		t.Fatalf("open session: %v, %v", err, paths)
	}
	for _, session := range []string{"cs_test_other", "cs_test_still", "cs_test_paid"} {
		if c.ExpireCheckout(t.Context(), session) == nil {
			t.Errorf("%s was reported closed", session)
		}
	}
	requests := len(paths)
	if c.ExpireCheckout(t.Context(), "../customers") == nil || len(paths) != requests {
		t.Error("an invalid session reached Stripe")
	}
}

// TestCancelAcceptsASubscriptionThatHasAlreadyEnded: Stripe refuses to change it, and
// only its own record of the end counts as one.
func TestCancelAcceptsASubscriptionThatHasAlreadyEnded(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method != http.MethodGet:
			w.WriteHeader(http.StatusNotFound)
		case r.URL.Path == "/v1/subscriptions/sub_ended":
			_, _ = w.Write([]byte(`{"id":"sub_ended","status":"canceled","ended_at":1800000000}`))
		default:
			_, _ = w.Write([]byte(`{"id":"sub_active","status":"active"}`))
		}
	}))
	defer server.Close()
	c, err := New(server.URL, "rk_test_fixture", server.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	for name, cancel := range map[string]func(string) (time.Time, error){
		"now":   func(id string) (time.Time, error) { return c.CancelSubscriptionNow(t.Context(), id) },
		"later": func(id string) (time.Time, error) { return c.CancelSubscriptionAt(t.Context(), id, time.Now()) },
	} {
		if at, err := cancel("sub_ended"); err != nil || at.Unix() != 1800000000 {
			t.Errorf("%s: an ended subscription gave %v, %v", name, at, err)
		}
		if _, err := cancel("sub_active"); err == nil {
			t.Errorf("%s: a refused end of an active subscription was confirmed", name)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

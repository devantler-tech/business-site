package numina

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSettledFollowsTheFundingRule(t *testing.T) {
	state := func(s string) *string { return &s }
	amount := func(s string) *json.Number { n := json.Number(s); return &n }
	split := func(paid, credited, writtenOff string) *Settlement {
		return &Settlement{Paid: json.Number(paid), Credited: json.Number(credited), WrittenOff: json.Number(writtenOff)}
	}
	// closed is booked, `paid` and nothing outstanding: Numina's own view.
	closed := func(total string, s *Settlement) Invoice {
		return Invoice{Status: "closed", Total: json.Number(total), PaymentState: state("paid"), OutstandingBalance: amount("0"), Settlement: s}
	}
	for _, tc := range []struct {
		name      string
		in        Invoice
		want      bool
		cancelled bool
	}{
		{"paid and nothing owed", Invoice{Status: "paid", Total: "2995.00", PaymentState: state("paid"), OutstandingBalance: amount("0"), Settlement: split("2995.00", "0", "0")}, true, false},
		{"paid with decimals", Invoice{Status: "paid", Total: "2995", PaymentState: state("paid"), OutstandingBalance: amount("0.00"), Settlement: split("2995.00", "0.00", "0.00")}, true, false},
		{"still owed", Invoice{Status: "sent", PaymentState: state("open"), OutstandingBalance: amount("2995.00")}, false, false},
		{"unmatched payment", Invoice{Status: "sent", PaymentState: state("covered_by_unmatched_payments"), OutstandingBalance: amount("2995.00")}, false, false},
		{"exchange difference", Invoice{Status: "sent", PaymentState: state("exchange_difference"), OutstandingBalance: amount("0.01")}, false, false},
		{"paid but a remainder", Invoice{Status: "paid", Total: "2995.00", PaymentState: state("paid"), OutstandingBalance: amount("10"), Settlement: split("2985.00", "0", "0")}, false, false},
		{"draft", Invoice{Status: "draft", Total: "2995.00", PaymentState: state("paid"), OutstandingBalance: amount("0"), Settlement: split("2995.00", "0", "0")}, false, false},
		{"no state", Invoice{Status: "sent", OutstandingBalance: amount("0")}, false, false},
		{"no balance", Invoice{Status: "paid", PaymentState: state("paid")}, false, false},
		// Closed without being paid in full (business-site#1514).
		{"reversed, nothing paid", closed("125", split("0", "0", "0")), false, true},
		{"credited", closed("125", split("0", "125", "0")), false, true},
		{"written off", closed("125", split("0", "0", "125")), false, true},
		{"part paid, rest credited", closed("125", split("100", "25", "0")), false, true},
		{"overpaid", closed("125", split("150", "0", "0")), false, true},
		{"closed with a difference", closed("125", split("124.99", "0", "0")), false, true},
		// An unreadable breakdown is neither: the charge waits.
		{"no breakdown", closed("125", nil), false, false},
		{"unreadable breakdown", closed("125", split("", "0", "0")), false, false},
		{"negative amount", closed("125", split("125", "-0.00", "0")), false, false},
		{"unreadable total", closed("", split("125", "0", "0")), false, false},
		// Another currency: Numina reports balances in DKK, so the total is not compared.
		{"paid in euro", Invoice{Status: "closed", Currency: "EUR", Total: "400", PaymentState: state("paid"), OutstandingBalance: amount("0"), Settlement: split("2984.00", "0", "0")}, true, false},
		{"credited in euro", Invoice{Status: "closed", Currency: "EUR", Total: "400", PaymentState: state("paid"), OutstandingBalance: amount("0"), Settlement: split("0", "2984.00", "0")}, false, true},
		{"euro closed with a difference", Invoice{Status: "closed", Currency: "EUR", Total: "400", PaymentState: state("paid"), OutstandingBalance: amount("0"), Settlement: &Settlement{Paid: "100.00", Credited: "0", WrittenOff: "0", Differences: "2884.00"}}, false, true},
	} {
		if got := tc.in.Settled(); got != tc.want {
			t.Errorf("%s: Settled()=%v", tc.name, got)
		}
		if got := tc.in.Cancelled(); got != tc.cancelled {
			t.Errorf("%s: Cancelled()=%v", tc.name, got)
		}
	}
}

func TestInvoiceDecodesTheSettlement(t *testing.T) {
	var in Invoice
	body := `{"id":"i","type":"invoice","status":"closed","total":125,"payment_state":"paid","outstanding_balance":0,"settlement":{"paid":0,"credited":0,"written_off":0,"differences":0}}`
	if err := json.Unmarshal([]byte(body), &in); err != nil {
		t.Fatal(err)
	}
	if in.Settlement == nil || in.Settled() || !in.Cancelled() {
		t.Fatalf("a reversed invoice must read as cancelled, not settled: %+v", in)
	}
}

func TestAmountIsExactDecimalKroner(t *testing.T) {
	for minor, want := range map[int64]string{300000: "3000.00", 239600: "2396.00", 7920: "79.20", 5: "0.05"} {
		if got := Amount(minor); string(got) != want {
			t.Errorf("Amount(%d)=%s, want %s", minor, got, want)
		}
	}
}

func TestMinorParsesExactAmounts(t *testing.T) {
	for in, want := range map[string]int64{"3750": 375000, "3750.0": 375000, "3750.00": 375000, "2396.5": 239650, "0.05": 5, "0": 0} {
		if got, ok := Minor(json.Number(in)); !ok || got != want {
			t.Errorf("Minor(%s)=%d,%v want %d", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "1.234", "-1", "+1", "1.", ".5", "1e3", "abc", "99999999999"} {
		if _, ok := Minor(json.Number(in)); ok {
			t.Errorf("Minor(%q) accepted", in)
		}
	}
}

func TestClientSendsKeyAndTokenAndHidesResponseText(t *testing.T) {
	var seen *http.Request
	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Clone(r.Context())
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch r.URL.Path {
		case "/v1/invoices":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"inv-1","status":"draft","memo":"Portal reference: x"}`))
		case "/v1/invoices/inv-1/send":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"forbidden","error_description":"private detail"}`))
		default:
			http.Redirect(w, r, "https://elsewhere.invalid/", http.StatusFound)
		}
	}))
	defer server.Close()
	c, err := New(server.URL, "fictional-token", server.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	created, err := c.CreateInvoice(t.Context(), "portal-KEY-acceptance", NewInvoice{ContactID: "c1", Items: []Line{{Description: "x", Quantity: 1, UnitPrice: Amount(239600)}}})
	if err != nil || created.ID != "inv-1" {
		t.Fatal("create failed", err)
	}
	if seen.Header.Get("Authorization") != "Bearer fictional-token" || seen.Header.Get("Idempotency-Key") != "portal-KEY-acceptance" {
		t.Fatal("token or idempotency key not sent")
	}
	items, _ := body["items"].([]any)
	var line map[string]any
	if len(items) == 1 {
		line, _ = items[0].(map[string]any)
	}
	if line["unit_price"] != 2396.0 || line["vat_code"] != "" {
		t.Fatalf("unit price not sent as a number: %v", body["items"])
	}
	err = c.SendInvoice(t.Context(), "k", "inv-1")
	if !IsStatus(err, http.StatusForbidden) || strings.Contains(err.Error(), "private detail") || !strings.Contains(err.Error(), "forbidden") {
		t.Fatalf("error lost its status or leaked text: %v", err)
	}
	if _, err = c.GetInvoice(t.Context(), "elsewhere"); !IsStatus(err, http.StatusFound) {
		t.Fatalf("redirect was followed: %v", err)
	}
	if _, err := New("ftp://numina.invalid", "x", nil); err == nil {
		t.Fatal("non-HTTP base URL accepted")
	}
	if _, err := New(DefaultBaseURL, "", nil); err == nil {
		t.Fatal("empty token accepted")
	}
}

// GET /v1/me reports the key's company and scopes. A refusal keeps its status
// and drops Numina's text.
func TestClientChecksCredentialsWithoutAScope(t *testing.T) {
	var seen *http.Request
	refuse := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Clone(r.Context())
		if refuse {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"invalid_token","error_description":"private detail"}`))
			return
		}
		_, _ = w.Write([]byte(`{"user":null,"company":{"id":"0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d","name":"Fictional","slug":"fictional"},"scopes":["contacts:read","invoices:read"],"auth_type":"api_key"}`))
	}))
	defer server.Close()
	c, err := New(server.URL, "fictional-token", server.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	me, err := c.Me(t.Context())
	if err != nil || me.Company.ID != "0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d" || len(me.Scopes) != 2 || me.Scopes[0] != "contacts:read" || me.Scopes[1] != "invoices:read" {
		t.Fatalf("credentials not read: %+v %v", me, err)
	}
	if seen.Method != http.MethodGet || seen.URL.Path != "/v1/me" || seen.Header.Get("Authorization") != "Bearer fictional-token" {
		t.Fatalf("credential check sent %s %s", seen.Method, seen.URL.Path)
	}
	refuse = true
	if _, err := c.Me(t.Context()); !IsStatus(err, http.StatusUnauthorized) || strings.Contains(err.Error(), "private detail") {
		t.Fatalf("refusal lost its status or leaked text: %v", err)
	}
}

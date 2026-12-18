package runtimeapp

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/identity"
)

// fixtureNuminaCompany is a fictional Numina company ID.
const fixtureNuminaCompany = "0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d"

func TestBillingConfigIsOptionalAndStrict(t *testing.T) {
	env := func(values map[string]string) func(string) string {
		return func(name string) string { return values[name] }
	}
	none, err := readBillingConfig(env(nil))
	if err != nil || none != (billingConfig{}) {
		t.Fatal("absent billing configuration was not empty", err)
	}
	defaults, err := readBillingConfig(env(map[string]string{"PORTAL_NUMINA_TOKEN_FILE": "/run/numina/token", "PORTAL_NUMINA_COMPANY_ID": fixtureNuminaCompany}))
	if err != nil || defaults.baseURL != "https://api.numina.app" || defaults.vatCode != "U25" || defaults.salesAccount != 1000 || defaults.companyID != fixtureNuminaCompany {
		t.Fatalf("defaults differ: %+v %v", defaults, err)
	}
	set, err := readBillingConfig(env(map[string]string{"PORTAL_NUMINA_TOKEN_FILE": "/run/numina/token", "PORTAL_NUMINA_COMPANY_ID": fixtureNuminaCompany, "PORTAL_NUMINA_API_URL": "https://sandbox.numina.invalid", "PORTAL_NUMINA_VAT_CODE": "U25", "PORTAL_NUMINA_SALES_ACCOUNT": "1010"}))
	if err != nil || set.baseURL != "https://sandbox.numina.invalid" || set.salesAccount != 1010 {
		t.Fatalf("explicit values differ: %+v %v", set, err)
	}
	keyed := func(values map[string]string) map[string]string {
		values["PORTAL_NUMINA_TOKEN_FILE"] = "/k"
		if _, ok := values["PORTAL_NUMINA_COMPANY_ID"]; !ok {
			values["PORTAL_NUMINA_COMPANY_ID"] = fixtureNuminaCompany
		}
		return values
	}
	for name, values := range map[string]map[string]string{
		"settings without a key":   {"PORTAL_NUMINA_VAT_CODE": "U25"},
		"company without a key":    {"PORTAL_NUMINA_COMPANY_ID": fixtureNuminaCompany},
		"relative key file":        {"PORTAL_NUMINA_TOKEN_FILE": "token", "PORTAL_NUMINA_COMPANY_ID": fixtureNuminaCompany},
		"key without a company":    keyed(map[string]string{"PORTAL_NUMINA_COMPANY_ID": ""}),
		"company that is no UUID":  keyed(map[string]string{"PORTAL_NUMINA_COMPANY_ID": "devantler-tech"}),
		"uppercase company":        keyed(map[string]string{"PORTAL_NUMINA_COMPANY_ID": strings.ToUpper(fixtureNuminaCompany)}),
		"company with a line feed": keyed(map[string]string{"PORTAL_NUMINA_COMPANY_ID": fixtureNuminaCompany + "\n"}),
		"plain HTTP":               keyed(map[string]string{"PORTAL_NUMINA_API_URL": "http://api.numina.app"}),
		"URL with credentials":     keyed(map[string]string{"PORTAL_NUMINA_API_URL": "https://u:p@api.numina.app"}),
		"URL with a path":          keyed(map[string]string{"PORTAL_NUMINA_API_URL": "https://api.numina.app/v1"}),
		"lowercase VAT code":       keyed(map[string]string{"PORTAL_NUMINA_VAT_CODE": "u25"}),
		"non-numeric account":      keyed(map[string]string{"PORTAL_NUMINA_SALES_ACCOUNT": "10a"}),
		"zero-padded account":      keyed(map[string]string{"PORTAL_NUMINA_SALES_ACCOUNT": "01000"}),
		"account out of range":     keyed(map[string]string{"PORTAL_NUMINA_SALES_ACCOUNT": "100000"}),
	} {
		if _, err := readBillingConfig(env(values)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	// Billing without the portal's own dependencies is refused as a whole.
	if _, err := ReadConfig(env(map[string]string{"PORTAL_NUMINA_TOKEN_FILE": "/run/numina/token", "PORTAL_NUMINA_COMPANY_ID": fixtureNuminaCompany})); err == nil {
		t.Fatal("billing configured without a portal")
	}
}

func TestBillingStartsOnlyWithAReadableKey(t *testing.T) {
	stop, err := startInvoiceBilling(nil, billingConfig{})
	if err != nil {
		t.Fatal(err)
	}
	stop()
	missing := billingConfig{tokenFile: filepath.Join(t.TempDir(), "absent"), baseURL: "https://api.numina.app", vatCode: "U25", salesAccount: 1000, companyID: fixtureNuminaCompany}
	if _, err := startInvoiceBilling(nil, missing); err == nil {
		t.Fatal("missing key file started billing")
	}
}

// fakeInvoiceTarget records what startup did to the invoice path.
type fakeInvoiceTarget struct {
	mu                    sync.Mutex
	linked, ran, withheld bool
}

func (f *fakeInvoiceTarget) LinkBillingContactReader(identity.BillingContactReader) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.linked = true
}

func (f *fakeInvoiceTarget) RunInvoiceBilling(ctx context.Context, _ identity.InvoiceBilling, _ time.Duration) {
	f.mu.Lock()
	f.ran = true
	f.mu.Unlock()
	<-ctx.Done()
}

func (f *fakeInvoiceTarget) WithholdInvoiceBilling() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.withheld = true
}

func (f *fakeInvoiceTarget) state() (linked, ran, withheld bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.linked, f.ran, f.withheld
}

// Only a key of the configured company with every invoice scope starts the
// invoice path. Any other answer, a refusal or a timeout withholds it, and
// startup still succeeds, so the rest of the site serves. The one log line
// names the reason and never the key.
func TestBillingTurnsOnOnlyForTheExpectedCompanyAndScopes(t *testing.T) {
	previousTimeout := numinaCredentialTimeout
	numinaCredentialTimeout = 200 * time.Millisecond
	t.Cleanup(func() { numinaCredentialTimeout = previousTimeout })
	const key = "fictional-key-for-the-credential-check"
	keyFile := filepath.Join(t.TempDir(), "numina-api-key")
	if err := os.WriteFile(keyFile, []byte(key+"\n"), 0o400); err != nil {
		t.Fatal(err)
	}
	allScopes := []string{"invoices:read", "invoices:write", "invoices:book", "contacts:read", "contacts:write"}
	me := func(company string, scopes []string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"user":      nil,
				"company":   map[string]string{"id": company, "name": "Fictional", "slug": "fictional"},
				"scopes":    scopes,
				"auth_type": "api_key",
			})
		}
	}
	status := func(code int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(code)
			_, _ = w.Write([]byte(`{"error":"invalid_token"}`))
		}
	}
	for _, tc := range []struct {
		name   string
		answer http.HandlerFunc
		on     bool
		reason string
	}{
		{"the configured company with every scope", me(fixtureNuminaCompany, append([]string{"journal:read"}, allScopes...)), true, ""},
		{"another company", me("00000000-0000-4000-8000-000000000002", allScopes), false, "belongs to another company"},
		{"missing scopes", me(fixtureNuminaCompany, []string{"invoices:read", "invoices:write", "contacts:read"}), false, "lacks the scopes invoices:book, contacts:write"},
		{"legacy scopes only", me(fixtureNuminaCompany, []string{"read:ledger", "write:ledger"}), false, "lacks the scopes invoices:read, invoices:write, invoices:book, contacts:read, contacts:write"},
		{"a revoked key", status(http.StatusUnauthorized), false, "returned status 401"},
		{"an archived company", status(http.StatusForbidden), false, "returned status 403"},
		{"a malformed answer", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{`)) }, false, "failed or timed out"},
		{"no answer in time", func(_ http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
		}, false, "failed or timed out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The handler hands over what it saw, so the test never reads
			// memory a still-running handler writes.
			type request struct{ path, authorization string }
			requests := make(chan request, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				select {
				case requests <- request{r.URL.Path, r.Header.Get("Authorization")}:
				default:
				}
				tc.answer(w, r)
			}))
			defer server.Close()
			var events bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&events, nil)))
			defer slog.SetDefault(previous)
			target := &fakeInvoiceTarget{}
			stop, err := startInvoiceBilling(target, billingConfig{tokenFile: keyFile, baseURL: server.URL, vatCode: "U25", salesAccount: 1010, companyID: fixtureNuminaCompany})
			if err != nil || stop == nil {
				t.Fatalf("startup failed instead of continuing: %v", err)
			}
			defer stop()
			select {
			case got := <-requests:
				if got.path != "/v1/me" || got.authorization != "Bearer "+key {
					t.Fatalf("the key was not checked with GET /v1/me: %q", got.path)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("startup never asked Numina about the key")
			}
			if tc.on {
				deadline := time.Now().Add(2 * time.Second)
				for {
					if linked, ran, withheld := target.state(); linked && ran && !withheld {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("a matching key did not start the invoice path")
					}
					time.Sleep(5 * time.Millisecond)
				}
				if events.Len() != 0 {
					t.Fatalf("a matching key logged: %q", events.String())
				}
				return
			}
			linked, ran, withheld := target.state()
			if linked || ran || !withheld {
				t.Fatalf("a refused key left invoice billing open: linked=%v ran=%v withheld=%v", linked, ran, withheld)
			}
			logged := events.String()
			if strings.Count(logged, "\n") != 1 || !strings.Contains(logged, "invoice billing is off") || !strings.Contains(logged, tc.reason) {
				t.Fatalf("want one line with %q, got %q", tc.reason, logged)
			}
			if strings.Contains(logged, key) || strings.Contains(logged, "credential-check") {
				t.Fatal("the log line carried the key")
			}
		})
	}
}

func TestCardConfigIsOptionalAndStrict(t *testing.T) {
	env := func(values map[string]string) func(string) string {
		return func(name string) string { return values[name] }
	}
	if c, err := readCardConfig(env(nil)); err != nil || c != (cardConfig{}) {
		t.Fatal("absent card configuration was not empty", err)
	}
	c, err := readCardConfig(env(map[string]string{"PORTAL_STRIPE_KEY_FILE": "/run/stripe/key", "PORTAL_STRIPE_WEBHOOK_SECRET_FILE": "/run/stripe/webhook", "PORTAL_STRIPE_TAX_RATE": "txr_moms25"}))
	if err != nil || c.baseURL != "https://api.stripe.com" || c.taxRate != "txr_moms25" {
		t.Fatalf("defaults differ: %+v %v", c, err)
	}
	for name, values := range map[string]map[string]string{
		"key without webhook secret": {"PORTAL_STRIPE_KEY_FILE": "/k"},
		"webhook secret without key": {"PORTAL_STRIPE_WEBHOOK_SECRET_FILE": "/w"},
		"relative files":             {"PORTAL_STRIPE_KEY_FILE": "k", "PORTAL_STRIPE_WEBHOOK_SECRET_FILE": "w"},
		"URL without files":          {"PORTAL_STRIPE_API_URL": "https://api.stripe.com"},
		"plain HTTP":                 {"PORTAL_STRIPE_KEY_FILE": "/k", "PORTAL_STRIPE_WEBHOOK_SECRET_FILE": "/w", "PORTAL_STRIPE_TAX_RATE": "txr_moms25", "PORTAL_STRIPE_API_URL": "http://api.stripe.com"},
		"URL with a path":            {"PORTAL_STRIPE_KEY_FILE": "/k", "PORTAL_STRIPE_WEBHOOK_SECRET_FILE": "/w", "PORTAL_STRIPE_TAX_RATE": "txr_moms25", "PORTAL_STRIPE_API_URL": "https://api.stripe.com/v1"},
		"files without a tax rate":   {"PORTAL_STRIPE_KEY_FILE": "/k", "PORTAL_STRIPE_WEBHOOK_SECRET_FILE": "/w"},
		"malformed tax rate":         {"PORTAL_STRIPE_KEY_FILE": "/k", "PORTAL_STRIPE_WEBHOOK_SECRET_FILE": "/w", "PORTAL_STRIPE_TAX_RATE": "25"},
		"tax rate without files":     {"PORTAL_STRIPE_TAX_RATE": "txr_moms25"},
	} {
		if _, err := readCardConfig(env(values)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := ReadConfig(env(map[string]string{"PORTAL_STRIPE_KEY_FILE": "/k", "PORTAL_STRIPE_WEBHOOK_SECRET_FILE": "/w", "PORTAL_STRIPE_TAX_RATE": "txr_moms25"})); err == nil {
		t.Fatal("card billing configured without a portal")
	}
	if err := enableCardBilling(nil, cardConfig{}); err != nil {
		t.Fatal(err)
	}
	if err := enableCardBilling(nil, cardConfig{keyFile: filepath.Join(t.TempDir(), "absent"), webhookSecretFile: "/absent", baseURL: "https://api.stripe.com"}); err == nil {
		t.Fatal("missing key file enabled card billing")
	}
}

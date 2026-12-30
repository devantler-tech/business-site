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
	"sync/atomic"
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
	if err != nil || defaults.baseURL != "https://api.numina.app" || defaults.vatCode != "U25" || defaults.salesAccount != 1010 || defaults.companyID != fixtureNuminaCompany {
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
		"settings without a key": {"PORTAL_NUMINA_VAT_CODE": "U25"},
		"company without a key":  {"PORTAL_NUMINA_COMPANY_ID": fixtureNuminaCompany},
		"relative key file":      {"PORTAL_NUMINA_TOKEN_FILE": "token", "PORTAL_NUMINA_COMPANY_ID": fixtureNuminaCompany},
		"plain HTTP":             keyed(map[string]string{"PORTAL_NUMINA_API_URL": "http://api.numina.app"}),
		"URL with credentials":   keyed(map[string]string{"PORTAL_NUMINA_API_URL": "https://u:p@api.numina.app"}),
		"URL with a path":        keyed(map[string]string{"PORTAL_NUMINA_API_URL": "https://api.numina.app/v1"}),
		"lowercase VAT code":     keyed(map[string]string{"PORTAL_NUMINA_VAT_CODE": "u25"}),
		"non-numeric account":    keyed(map[string]string{"PORTAL_NUMINA_SALES_ACCOUNT": "10a"}),
		"zero-padded account":    keyed(map[string]string{"PORTAL_NUMINA_SALES_ACCOUNT": "01000"}),
		"account out of range":   keyed(map[string]string{"PORTAL_NUMINA_SALES_ACCOUNT": "100000"}),
	} {
		if _, err := readBillingConfig(env(values)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	// A missing or malformed company does not stop startup: the credential
	// check withholds the invoice path instead.
	for name, company := range map[string]string{
		"no company":         "",
		"no UUID":            "devantler-tech",
		"uppercase":          strings.ToUpper(fixtureNuminaCompany),
		"trailing line feed": fixtureNuminaCompany + "\n",
	} {
		got, err := readBillingConfig(env(keyed(map[string]string{"PORTAL_NUMINA_COMPANY_ID": company})))
		if err != nil || got.tokenFile != "/k" || got.companyID != company {
			t.Errorf("a key with %s stopped startup: %+v %v", name, got, err)
		}
	}
	// Billing without the portal's own dependencies is refused as a whole.
	if _, err := ReadConfig(env(map[string]string{"PORTAL_NUMINA_TOKEN_FILE": "/run/numina/token", "PORTAL_NUMINA_COMPANY_ID": fixtureNuminaCompany})); err == nil {
		t.Fatal("billing configured without a portal")
	}
}

func TestBillingStartsOnlyWithAReadableKey(t *testing.T) {
	stop, err := startInvoiceBilling(t.Context(), nil, billingConfig{})
	if err != nil {
		t.Fatal(err)
	}
	stop()
	missing := billingConfig{tokenFile: filepath.Join(t.TempDir(), "absent"), baseURL: "https://api.numina.app", vatCode: "U25", salesAccount: 1010, companyID: fixtureNuminaCompany}
	if _, err := startInvoiceBilling(t.Context(), nil, missing); err == nil {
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

func (f *fakeInvoiceTarget) ResumeInvoiceBilling() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.withheld = false
}

func (f *fakeInvoiceTarget) state() (linked, ran, withheld bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.linked, f.ran, f.withheld
}

// lockedBuffer collects log lines written by the background check.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// eventually waits up to two seconds for done to hold.
func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
	}
}

// fictionalNuminaKey is the key every startup test projects.
const fictionalNuminaKey = "fictional-key-for-the-credential-check"

func fictionalKeyFile(t *testing.T) string {
	t.Helper()
	keyFile := filepath.Join(t.TempDir(), "numina-api-key")
	if err := os.WriteFile(keyFile, []byte(fictionalNuminaKey+"\n"), 0o400); err != nil {
		t.Fatal(err)
	}
	return keyFile
}

func numinaMe(company string, scopes ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"user":      nil,
			"company":   map[string]string{"id": company, "name": "Fictional", "slug": "fictional"},
			"scopes":    scopes,
			"auth_type": "api_key",
		})
	}
}

func numinaStatus(code int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(code)
		_, _ = w.Write([]byte(`{"error":"fictional"}`))
	}
}

var allNuminaScopes = []string{"invoices:read", "invoices:write", "invoices:book", "contacts:read", "contacts:write"}

// numinaStartup runs startInvoiceBilling against a fake Numina that gives the
// answers in turn, repeating the last, with fast retries and captured logs.
type numinaStartup struct {
	target *fakeInvoiceTarget
	events *lockedBuffer
	calls  *atomic.Int32
	seen   chan string
}

func startAgainstNumina(t *testing.T, company string, answers ...http.HandlerFunc) numinaStartup {
	t.Helper()
	for name, value := range map[*time.Duration]time.Duration{&numinaCredentialTimeout: 200 * time.Millisecond, &numinaCredentialRetry: 10 * time.Millisecond, &numinaCredentialRetryMax: 40 * time.Millisecond} {
		previous := *name
		*name = value
		t.Cleanup(func() { *name = previous })
	}
	s := numinaStartup{target: &fakeInvoiceTarget{}, events: &lockedBuffer{}, calls: &atomic.Int32{}, seen: make(chan string, 64)}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(s.calls.Add(1))
		select {
		case s.seen <- r.Method + " " + r.URL.Path + " " + r.Header.Get("Authorization"):
		default:
		}
		answers[min(n, len(answers))-1](w, r)
	}))
	t.Cleanup(server.Close)
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(s.events, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	stop, err := startInvoiceBilling(t.Context(), s.target, billingConfig{tokenFile: fictionalKeyFile(t), baseURL: server.URL, vatCode: "U25", salesAccount: 1010, companyID: company})
	if err != nil || stop == nil {
		t.Fatalf("startup failed instead of continuing: %v", err)
	}
	t.Cleanup(stop)
	return s
}

func (s numinaStartup) logged() string { return s.events.String() }

// Startup never waits for Numina: the invoice path starts withheld and the
// site serves while the check runs in the background.
func TestBillingStartupDoesNotWaitForNumina(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	began := time.Now()
	s := startAgainstNumina(t, fixtureNuminaCompany, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	if elapsed := time.Since(began); elapsed > numinaCredentialTimeout/2 {
		t.Fatalf("startup waited %v for Numina", elapsed)
	}
	if linked, ran, withheld := s.target.state(); linked || ran || !withheld {
		t.Fatalf("the invoice path was open before Numina answered: linked=%v ran=%v withheld=%v", linked, ran, withheld)
	}
}

// Only a key of the configured company with every invoice scope starts the
// invoice path. A definite refusal keeps it withheld without asking again, and
// startup still succeeds, so the rest of the site serves. A key of the company
// that can read contacts still serves the card path's country check. The one
// log line names the reason and never the key.
func TestBillingTurnsOnOnlyForTheExpectedCompanyAndScopes(t *testing.T) {
	for _, tc := range []struct {
		name, company string
		answer        http.HandlerFunc
		on, linked    bool
		reason        string
	}{
		{"the configured company with every scope", fixtureNuminaCompany, numinaMe(fixtureNuminaCompany, append([]string{"journal:read"}, allNuminaScopes...)...), true, true, ""},
		{"Numina writes the company in capitals", fixtureNuminaCompany, numinaMe(strings.ToUpper(fixtureNuminaCompany), allNuminaScopes...), true, true, ""},
		{"another company", fixtureNuminaCompany, numinaMe("00000000-0000-4000-8000-000000000002", allNuminaScopes...), false, false, "belongs to another company"},
		{"no invoice booking, but contacts", fixtureNuminaCompany, numinaMe(fixtureNuminaCompany, "invoices:read", "invoices:write", "contacts:read", "contacts:write"), false, true, "lacks the scopes invoices:book"},
		{"missing scopes", fixtureNuminaCompany, numinaMe(fixtureNuminaCompany, "invoices:read", "invoices:write"), false, false, "lacks the scopes invoices:book, contacts:read, contacts:write"},
		{"legacy scopes only", fixtureNuminaCompany, numinaMe(fixtureNuminaCompany, "read:ledger", "write:ledger"), false, false, "lacks the scopes invoices:read, invoices:write, invoices:book, contacts:read, contacts:write"},
		{"a revoked key", fixtureNuminaCompany, numinaStatus(http.StatusUnauthorized), false, false, "returned status 401"},
		{"an archived company", fixtureNuminaCompany, numinaStatus(http.StatusForbidden), false, false, "returned status 403"},
		{"no company configured", "", numinaMe(fixtureNuminaCompany, allNuminaScopes...), false, false, "PORTAL_NUMINA_COMPANY_ID is missing"},
		{"a company that is no UUID", "devantler-tech", numinaMe(fixtureNuminaCompany, allNuminaScopes...), false, false, "PORTAL_NUMINA_COMPANY_ID is missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := startAgainstNumina(t, tc.company, tc.answer)
			if tc.on {
				eventually(t, "a matching key did not start the invoice path", func() bool {
					linked, ran, withheld := s.target.state()
					return linked && ran && !withheld
				})
				if got := <-s.seen; got != "GET /v1/me Bearer "+fictionalNuminaKey {
					t.Fatalf("the key was not checked with GET /v1/me: %q", strings.Fields(got)[:2])
				}
				if s.logged() != "" {
					t.Fatalf("a matching key logged: %q", s.logged())
				}
				return
			}
			eventually(t, "a refused key logged nothing", func() bool { return strings.Contains(s.logged(), "invoice billing is off") })
			time.Sleep(5 * numinaCredentialRetryMax)
			linked, ran, withheld := s.target.state()
			if ran || !withheld || linked != tc.linked {
				t.Fatalf("a refused key: linked=%v (want %v) ran=%v withheld=%v", linked, tc.linked, ran, withheld)
			}
			calls := int32(1)
			if tc.company != fixtureNuminaCompany {
				calls = 0 // nothing to check the key against
			}
			if got := s.calls.Load(); got != calls {
				t.Fatalf("a definite refusal asked Numina %d times, want %d", got, calls)
			}
			logged := s.logged()
			if strings.Count(logged, "\n") != 1 || !strings.Contains(logged, tc.reason) {
				t.Fatalf("want one line with %q, got %q", tc.reason, logged)
			}
			if strings.Contains(logged, fictionalNuminaKey) || strings.Contains(logged, "credential-check") {
				t.Fatal("the log line carried the key")
			}
		})
	}
}

// An inconclusive check keeps the invoice path withheld and asks again with
// backoff; once Numina confirms the key, the path opens. While Numina never
// answers, the path stays withheld and the checks continue.
func TestBillingRetriesAnInconclusiveCheck(t *testing.T) {
	slow := func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}
	pass := numinaMe(fixtureNuminaCompany, allNuminaScopes...)
	for _, tc := range []struct {
		name   string
		first  http.HandlerFunc
		reason string
	}{
		{"no answer in time", slow, "failed or timed out"},
		{"a malformed answer", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{`)) }, "failed or timed out"},
		{"missing company", numinaMe("", allNuminaScopes...), "failed or timed out"},
		{"missing scopes field", func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"company": map[string]string{"id": fixtureNuminaCompany}})
		}, "failed or timed out"},
		{"a server error", numinaStatus(http.StatusBadGateway), "returned status 502"},
		{"rate limited", numinaStatus(http.StatusTooManyRequests), "returned status 429"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := startAgainstNumina(t, fixtureNuminaCompany, tc.first, tc.first, pass)
			eventually(t, "the key was not confirmed after Numina recovered", func() bool {
				linked, ran, withheld := s.target.state()
				return linked && ran && !withheld
			})
			if got := s.calls.Load(); got != 3 {
				t.Fatalf("Numina was asked %d times, want 3", got)
			}
			logged := s.logged()
			if strings.Count(logged, "\n") != 2 || strings.Count(logged, "until Numina confirms the key") != 2 || !strings.Contains(logged, tc.reason) {
				t.Fatalf("want two retry lines with %q, got %q", tc.reason, logged)
			}
			if strings.Contains(logged, fictionalNuminaKey) {
				t.Fatal("the log line carried the key")
			}
		})
	}
	t.Run("Numina never answers", func(t *testing.T) {
		s := startAgainstNumina(t, fixtureNuminaCompany, numinaStatus(http.StatusServiceUnavailable))
		eventually(t, "the check was not retried", func() bool { return s.calls.Load() >= 4 })
		if linked, ran, withheld := s.target.state(); linked || ran || !withheld {
			t.Fatalf("an unconfirmed key opened the invoice path: linked=%v ran=%v withheld=%v", linked, ran, withheld)
		}
	})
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

//go:build portalvisual

package identity

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// TestBrowserVisualFixture is an explicitly synthetic, loopback-only UI runner.
// Its gateway translates HTTP localhost to the TLS application/broker fixture
// so visual testing needs no certificate-warning bypass or trust-store edits.
// This gateway is not production ingress/origin-security evidence: ordinary
// untagged tests exercise the strict HTTPS and origin checks directly.
func TestBrowserVisualFixture(t *testing.T) {
	b := newBrowserFixture(t)
	sharingFlags(t, b, true, true, true, true, true)
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-requests", "portal-triage", "portal-proposals", "portal-proposal-sharing", "portal-contact-verification", "portal-proposal-acceptance", "portal-work-approvals"}, []any{true, true, true, true, true, true, true, true})
	b.mu.Lock()
	b.claims = map[string]any{"email": "fixture@example.invalid", "email_verified": true}
	b.mu.Unlock()
	for _, subject := range []string{"client-a", "client-b"} {
		triageSignIn(t, b, subject, subject, "client")
		form := requestForm(t, b)
		form.Set("title", "Fictional "+subject+" project")
		form.Set("brief", "A fictional brief for reviewing the private inbox.\nNo work is approved by reading this request.")
		if status, _, _ := b.request("POST", "/portal/requests", form, b.site.URL); status != 303 {
			t.Fatal("synthetic client request failed")
		}
	}
	var requestID string
	if err := b.pool.QueryRow(t.Context(), `SELECT id FROM portal_requests WHERE client_id='client-a'`).Scan(&requestID); err != nil {
		t.Fatal(err)
	}
	operator := enroll(t, b.svc, b.f, "operator", "fictional-operator", "operator")
	proposal := projectProposal{Key: secret(), Scope: "A fictional website iteration", Deliverables: "Accessible public pages", Currency: "DKK", OneTimeMinor: 375000, MonthlyMinor: 12500, OneTimeTerms: "One agreed iteration", MonthlyTerms: "Hosting and routine maintenance"}
	proposal.Processing = fixtureProcessingSchedule
	if err := b.svc.persistProposal(t.Context(), operator, requestID, proposal); err != nil {
		t.Fatal(err)
	}
	if err := b.svc.persistVisibilityChecked(t.Context(), operator, requestID, visibilityDecision{Key: secret(), ExpectedProposal: 1, Proposal: 1, Action: "share"}, nil); err != nil {
		t.Fatal(err)
	}
	client := enroll(t, b.svc, b.f, "visual-consent", "client-a", "client")
	review, err := b.svc.prepareProposalReview(t.Context(), client, requestID)
	if err != nil {
		t.Fatal(err)
	}
	acceptance, err := b.svc.acceptProposalChecked(t.Context(), client, requestID, review.Key, nil)
	if err != nil {
		t.Fatal(err)
	}
	invoice := projectInvoice{Key: secret(), Acceptance: acceptance.ID, Reference: "TEST-VISUAL-01", Purpose: "Fictional agreed iteration installment", AmountMinor: 12500, NetMinor: pgtype.Int8{Int64: 10000, Valid: true}, VATMinor: pgtype.Int8{Int64: 2500, Valid: true}}
	if err := b.svc.persistInvoice(t.Context(), operator, requestID, invoice); err != nil {
		t.Fatal(err)
	}
	if err := b.svc.persistCredit(t.Context(), operator, requestID, 1, creditRevision{Key: secret(), Source: "fixture-bank", Reference: "visual-transfer", State: "confirmed", AmountMinor: 12500, Note: "Fictional observation; no bank connection"}); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	b.subject = "operator"
	b.mu.Unlock()
	origin := startVisualGateway(t, b, "client-a")
	checkVisualGateway(t, origin)
}

func startVisualGateway(t *testing.T, b *browserFixture, clientSubject string) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	origin := "http://localhost:" + fmt.Sprint(listener.Addr().(*net.TCPAddr).Port)
	// Keep the fixture TLS transport, but forward cookies only from each browser.
	siteClient, brokerClient := *b.site.Client(), *b.broker.Client()
	for _, client := range []*http.Client{&siteClient, &brokerClient} {
		client.Jar = nil
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && (r.URL.Path == "/portal/sign-in" || r.URL.Path == "/portal/contact/verify") {
			b.mu.Lock()
			b.expectedScope = "openid"
			if r.URL.Path == "/portal/contact/verify" {
				b.expectedScope = "openid email"
			}
			b.mu.Unlock()
		}
		// Fixed fictional broker actors only, confined to this opt-in test gateway.
		// Switching the simulated actor is not real authentication or federation.
		if r.Method == http.MethodGet && (r.URL.Path == "/fixture/client" || r.URL.Path == "/fixture/operator") {
			subject := "operator"
			if r.URL.Path == "/fixture/client" {
				subject = clientSubject
			}
			b.mu.Lock()
			b.subject = subject
			b.mu.Unlock()
			http.Redirect(w, r, "/portal/sign-in", http.StatusSeeOther)
			return
		}
		base, client, path := b.site.URL, &siteClient, r.URL.RequestURI()
		if strings.HasPrefix(r.URL.Path, "/fixture/broker/") {
			base, client, path = b.broker.URL, &brokerClient, strings.TrimPrefix(r.URL.RequestURI(), "/fixture/broker")
		}
		req, err := http.NewRequestWithContext(r.Context(), r.Method, base+path, r.Body)
		if err != nil {
			http.Error(w, "Fixture unavailable", http.StatusServiceUnavailable)
			return
		}
		req.Header = r.Header.Clone()
		// The HTTP-only visual gateway uses separate fixture cookie names. The
		// actual application's Secure/__Host- cookies remain unchanged and are
		// independently exercised over TLS by the ordinary HTTP regression suite.
		req.Header.Del("Cookie")
		for _, cookie := range r.Cookies() {
			if strings.HasPrefix(cookie.Name, "portal_visual_") {
				cookieCopy := *cookie
				cookieCopy.Name = "__Host-portal_" + strings.TrimPrefix(cookieCopy.Name, "portal_visual_")
				req.AddCookie(&cookieCopy)
			}
		}
		if req.Header.Get("Origin") == origin {
			req.Header.Set("Origin", b.site.URL)
		}
		if req.Header.Get("Referer") != "" {
			req.Header.Set("Referer", b.site.URL+"/portal/sign-in")
		}
		res, err := client.Do(req)
		if err != nil {
			http.Error(w, "Fixture unavailable", http.StatusServiceUnavailable)
			return
		}
		defer func() {
			if err := res.Body.Close(); err != nil {
				t.Error("synthetic response cleanup failed")
			}
		}()
		for key, values := range res.Header {
			if key == "Set-Cookie" || key == "Content-Length" {
				continue
			}
			for _, value := range values {
				w.Header().Add(key, value)
			}
		}
		for _, cookie := range res.Cookies() {
			cookieCopy := *cookie
			cookieCopy.Name = strings.Replace(cookieCopy.Name, "__Host-portal_", "portal_visual_", 1)
			cookieCopy.Secure = false
			http.SetCookie(w, &cookieCopy)
		}
		if location := res.Header.Get("Location"); strings.HasPrefix(location, b.broker.URL) {
			u, _ := url.Parse(location)
			w.Header().Set("Location", origin+"/fixture/broker"+u.RequestURI())
		} else if strings.HasPrefix(location, b.site.URL) {
			w.Header().Set("Location", origin+strings.TrimPrefix(location, b.site.URL))
		}
		w.WriteHeader(res.StatusCode)
		if r.Method == http.MethodPost && (r.URL.Path == "/portal/sign-in" || r.URL.Path == "/portal/contact/verify") && res.StatusCode == http.StatusOK {
			body, readErr := io.ReadAll(io.LimitReader(res.Body, 64*1024+1))
			if readErr != nil || len(body) > 64*1024 {
				return
			}
			// Rewrite only this fictional gateway's native broker navigation.
			_, _ = io.WriteString(w, strings.ReplaceAll(string(body), b.broker.URL+"/auth", origin+"/fixture/broker/auth"))
			return
		}
		_, _ = io.Copy(w, res.Body)
	})}
	t.Cleanup(func() { _ = server.Close() })
	go func() { _ = server.Serve(listener) }()
	return origin
}

func checkVisualGateway(t *testing.T, origin string) {
	t.Helper()
	if !t.Run("ConcurrentPageLoads", func(t *testing.T) {
		client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		for i := range 8 {
			t.Run(fmt.Sprint(i), func(t *testing.T) {
				t.Parallel()
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, origin+"/portal/sign-in", nil)
				if err != nil {
					t.Fatal(err)
				}
				res, err := client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				if res.StatusCode != http.StatusSeeOther {
					t.Errorf("synthetic sign-in status = %d; want 303 to the broker", res.StatusCode)
				}
				if _, err := io.Copy(io.Discard, res.Body); err != nil {
					t.Error(err)
				}
				if err := res.Body.Close(); err != nil {
					t.Error(err)
				}
			})
		}
	}) {
		return
	}
	if !t.Run("SeparateBrowserSessions", func(t *testing.T) {
		operator, client := newVisualBrowser(t), newVisualBrowser(t)
		visit := func(browser *http.Client, path, want, other string) {
			t.Helper()
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, origin+path, nil)
			if err != nil {
				t.Fatal(err)
			}
			res, err := browser.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, readErr := io.ReadAll(res.Body)
			closeErr := res.Body.Close()
			if readErr != nil || closeErr != nil {
				t.Fatal("read browser fixture response", readErr, closeErr)
			}
			page := string(body)
			if res.StatusCode != http.StatusOK || !strings.Contains(page, want) ||
				(other != "" && strings.Contains(page, other)) {
				t.Errorf("%s did not show the expected fictional workspace: %d", path, res.StatusCode)
			}
		}
		visit(operator, "/fixture/operator", "fictional-operator", "")
		visit(client, "/fixture/client", "Your client portal", "fictional-operator")
		visit(client, "/portal/requests", "Fictional client-a project", "Fictional client-b project")
		visit(operator, "/portal/operator/requests", "Fictional client-b project", "")
	}) {
		return
	}
	// Short mode checks concurrent forwarding without opening an interactive lease.
	if testing.Short() {
		return
	}
	fmt.Printf("SYNTHETIC_VISUAL_URL=%s/portal/sign-in?lang=da\n", origin)
	// Bounded interactive proof, never an unattended production service.
	select {
	case <-t.Context().Done():
	case <-time.After(10 * time.Minute):
	}
}

func newVisualBrowser(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Timeout: 5 * time.Second, Jar: jar}
}

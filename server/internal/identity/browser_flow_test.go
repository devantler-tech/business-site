package identity

// cspell:words afbrudt

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/open-feature/go-sdk/openfeature"
)

type browserFixture struct {
	t                testing.TB
	f                brokerFixture
	svc              *Foundation
	pool             *pgxpool.Pool
	flags            *openfeature.EvaluationAPI
	site, broker     *httptest.Server
	client           *http.Client
	mu               sync.RWMutex
	handler          http.Handler
	subject          string
	claims           map[string]any
	expectedScope    string
	codes            map[string]url.Values
	exchanges        atomic.Int32
	redirectExchange bool
	// callbackPath is the portal callback the broker expects; "" means "/portal/callback".
	callbackPath        string
	unexpectedExchanges atomic.Int32
}

// configure replaces synthetic token behavior while the broker is serving.
// Claim maps are immutable after publication; each configuration owns its map.
func (b *browserFixture) configure(claims map[string]any, redirect bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.claims = claims
	b.redirectExchange = redirect
}

// reconnect replaces only the handler; its separate pool is owned by the test.
func (b *browserFixture) reconnect(ctx context.Context) *pgxpool.Pool {
	b.t.Helper()
	pool, err := pgxpool.New(ctx, b.pool.Config().ConnString())
	if err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(pool.Close)
	handler := browserHandler(b.t, New(pool, b.f.broker, b.flags.NewClient()), b.site.URL+"/portal/callback")
	b.mu.Lock()
	b.handler = handler
	b.mu.Unlock()
	return pool
}

func startedBrowserAttempt(t *testing.T) (*browserFixture, *url.URL, url.Values) {
	t.Helper()
	b := newBrowserFixture(t)
	callback := b.startInvited("client-a", "client-a", "client")
	u, err := url.Parse(callback)
	if err != nil {
		t.Fatal(err)
	}
	return b, u, u.Query()
}

// newBrowserFixture creates isolated TLS application/broker servers and resets
// only the explicitly named, disposable identity database.
func newBrowserFixture(t testing.TB) *browserFixture {
	t.Helper()
	return newBrowserFixtureOnPool(t, fixtureDB(t))
}

// newBrowserFixtureOnPool keeps independent TLS brokers, sessions and SDKs while
// a parent-owned expiry cohort shares its already-reset disposable database.
func newBrowserFixtureOnPool(t testing.TB, pool *pgxpool.Pool) *browserFixture {
	t.Helper()
	b := &browserFixture{t: t, pool: pool, flags: flagAPI(t, true), subject: "client-a", codes: map[string]url.Values{}, handler: http.NotFoundHandler()}
	key, err := fixtureSigningKey()
	if err != nil {
		t.Fatal(err)
	}
	b.f.key = key
	b.broker = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]any{"issuer": b.f.issuer, "authorization_endpoint": b.f.issuer + "/authorize", "token_endpoint": b.f.issuer + "/token", "jwks_uri": b.f.issuer + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
		case "/keys":
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]any{"kty": "RSA", "kid": "fixture", "use": "sig", "alg": "RS256", "n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": "AQAB"}}})
		case "/authorize":
			q := r.URL.Query()
			b.mu.RLock()
			scope := b.expectedScope
			b.mu.RUnlock()
			if scope == "" {
				scope = "openid"
			}
			if q.Get("client_id") != "portal-fixture" || q.Get("response_type") != "code" || q.Get("scope") != scope || q.Get("nonce") == "" || q.Get("state") == "" || q.Get("code_challenge_method") != "S256" || len(q.Get("code_challenge")) != 43 || q.Get("redirect_uri") != b.callbackURL() {
				http.Error(w, "invalid synthetic authorization", 400)
				return
			}
			code := secret()
			b.mu.Lock()
			b.codes[code] = q
			b.mu.Unlock()
			http.Redirect(w, r, q.Get("redirect_uri")+"?code="+url.QueryEscape(code)+"&state="+url.QueryEscape(q.Get("state")), http.StatusSeeOther)
		case "/token":
			b.exchanges.Add(1)
			b.mu.RLock()
			redirect := b.redirectExchange
			b.mu.RUnlock()
			if redirect {
				http.Redirect(w, r, b.f.issuer+"/unexpected-token", http.StatusTemporaryRedirect)
				return
			}
			_ = r.ParseForm()
			id, pass, _ := r.BasicAuth()
			b.mu.Lock()
			q, ok := b.codes[r.Form.Get("code")]
			delete(b.codes, r.Form.Get("code"))
			sub, changes := b.subject, b.claims
			b.mu.Unlock()
			challenge := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if !ok || id != "portal-fixture" || pass != "synthetic-client-secret" || r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("redirect_uri") != q.Get("redirect_uri") || base64.RawURLEncoding.EncodeToString(challenge[:]) != q.Get("code_challenge") {
				http.Error(w, "invalid synthetic code exchange", 400)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "synthetic-unused-access", "token_type": "Bearer", "id_token": b.f.token(t, sub, q.Get("nonce"), changes)})
		case "/unexpected-token":
			b.unexpectedExchanges.Add(1)
			http.Error(w, "unexpected destination", 400)
		default:
			http.NotFound(w, r)
		}
	}))
	b.f.issuer = b.broker.URL
	b.f.ctx = oidc.ClientContext(context.Background(), b.broker.Client())
	b.f.broker, err = NewBroker(b.f.ctx, b.f.issuer, "portal-fixture")
	if err != nil {
		t.Fatal(err)
	}
	b.svc = New(b.pool, b.f.broker, b.flags.NewClient())
	b.site = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.mu.RLock()
		h := b.handler
		b.mu.RUnlock()
		h.ServeHTTP(w, r)
	}))
	b.mu.Lock()
	b.handler = browserHandler(t, b.svc, b.site.URL+"/portal/callback")
	b.mu.Unlock()
	b.client = b.site.Client()
	b.client.Jar, _ = cookiejar.New(nil)
	b.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	t.Cleanup(b.site.Close)
	t.Cleanup(b.broker.Close)
	return b
}

// request sends one TLS application request without following redirects.
func (b *browserFixture) request(method, path string, form url.Values, origin string) (int, string, http.Header) {
	b.t.Helper()
	req, err := http.NewRequest(method, b.site.URL+path, strings.NewReader(form.Encode()))
	if err != nil {
		b.t.Fatal(err)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	res, err := b.client.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() {
		if err := res.Body.Close(); err != nil {
			b.t.Error("fixture response cleanup failed")
		}
	}()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		b.t.Fatal(err)
	}
	return res.StatusCode, string(body), res.Header
}

var csrfInput = regexp.MustCompile(`name="csrf_token" value="([^"]+)"`)

// csrf obtains the actual server-generated token from a rendered form.
func (b *browserFixture) csrf(path string) string {
	b.t.Helper()
	status, body, _ := b.request("GET", path, nil, "")
	if status != 200 {
		b.t.Fatalf("form status=%d want 200: %s", status, body)
	}
	m := csrfInput.FindStringSubmatch(body)
	if len(m) != 2 {
		b.t.Fatal("CSRF form token missing")
	}
	return html.UnescapeString(m[1])
}

// invite provisions one fictional subject through the trusted control plane.
func (b *browserFixture) invite(subject, client, role string) {
	b.t.Helper()
	if err := b.svc.Invite(b.f.ctx, Invitation{b.f.issuer, subject, client, role, time.Now().Add(time.Hour)}); err != nil {
		b.t.Fatal(err)
	}
}

// startInvited invites one fictional subject, then starts its sign-in.
func (b *browserFixture) startInvited(subject, client, role string) string {
	b.t.Helper()
	b.invite(subject, client, role)
	return b.start()
}

// TestBrowserSignInGoesStraightToTheBroker: opening the portal or its sign-in
// address without a session starts one attempt-bound login at the configured
// broker, with no portal page first and nothing taken from the caller's query.
func TestBrowserSignInGoesStraightToTheBroker(t *testing.T) {
	b := newBrowserFixture(t)
	for _, path := range []string{"/portal/sign-in?lang=en&return_to=https://attacker.example.invalid", "/portal/?lang=da&role=operator"} {
		status, body, headers := b.request("GET", path, nil, "")
		if status != http.StatusSeeOther || headers.Get("Cache-Control") != "no-store" || strings.Contains(body, "<form") {
			t.Fatalf("%s did not redirect straight to the login: status=%d", path, status)
		}
		u, err := url.Parse(headers.Get("Location"))
		if err != nil || u.Scheme+"://"+u.Host != b.broker.URL || u.Path != "/authorize" || u.Query().Get("code_challenge_method") != "S256" || u.Query().Get("nonce") == "" || u.Query().Get("state") == "" {
			t.Fatalf("%s did not start an attempt-bound login at the configured broker", path)
		}
		if strings.Contains(u.String(), "attacker.example.invalid") || strings.Contains(u.String(), "operator") {
			t.Fatal("the caller's query leaked into the login request")
		}
	}
}

// TestBrowserMemberIsNotSignedOutBySignIn: a member who opens the sign-in address
// goes home, so a link there cannot end someone's session.
func TestBrowserMemberIsNotSignedOutBySignIn(t *testing.T) {
	b := newBrowserFixture(t)
	b.finish(b.startInvited("client-a", "client-a", "client"))
	status, _, headers := b.request("GET", "/portal/sign-in?lang=da", nil, "")
	if status != http.StatusSeeOther || headers.Get("Location") != "/portal/?lang=da" {
		t.Fatalf("member sign-in did not go home: status=%d location=%s", status, headers.Get("Location"))
	}
	if status, _, _ = b.request("GET", "/portal/?lang=da", nil, ""); status != http.StatusOK {
		t.Fatalf("member lost the session: %d", status)
	}
}

func brokerHandoffAddress(t testing.TB, body string) string {
	t.Helper()
	links := regexp.MustCompile(`<a id="broker-continue" href="([^"]+)"`).FindAllStringSubmatch(body, -1)
	if len(links) != 1 {
		t.Fatal("missing or ambiguous native broker continuation")
	}
	return html.UnescapeString(links[0][1])
}

func brokerHandoffRefreshAddress(t testing.TB, body string) string {
	t.Helper()
	refreshes := regexp.MustCompile(`<meta http-equiv="refresh" content="0;url=([^"]+)">`).FindAllStringSubmatch(body, -1)
	if len(refreshes) != 1 {
		t.Fatal("missing or ambiguous native broker refresh")
	}
	return html.UnescapeString(refreshes[0][1])
}

// start follows the real sign-in redirect and the synthetic broker's redirect.
// A signed-in member goes home from sign-in, so it signs out first.
func (b *browserFixture) start() string {
	b.t.Helper()
	return b.startAt("/portal/sign-in?lang=da&return_to=https://attacker.example.invalid&role=operator")
}

// startAt starts a sign-in from one of the portal's sign-in links.
func (b *browserFixture) startAt(path string) string {
	b.t.Helper()
	status, body, headers := b.request("GET", path, nil, "")
	if status == http.StatusSeeOther && headers.Get("Location") == "/portal/?lang=da" {
		b.signOut()
		status, body, headers = b.request("GET", path, nil, "")
	}
	if status != http.StatusSeeOther {
		b.t.Fatalf("login start status=%d want 303: %s", status, body)
	}
	return b.authorize(headers.Get("Location"))
}

// signOut posts the workspace's own sign-out form.
func (b *browserFixture) signOut() {
	b.t.Helper()
	token := b.csrf("/portal/?lang=da")
	if s, _, _ := b.request("POST", "/portal/logout", url.Values{"csrf_token": {token}}, b.site.URL); s != http.StatusOK {
		b.t.Fatalf("sign-out status=%d", s)
	}
}

// authorize follows the synthetic broker's authorization redirect and returns the
// portal address it sends the browser back to.
func (b *browserFixture) authorize(address string) string {
	b.t.Helper()
	req, err := http.NewRequestWithContext(b.t.Context(), "GET", address, nil)
	if err != nil {
		b.t.Fatal(err)
	}
	client := b.broker.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer func() {
		if err := res.Body.Close(); err != nil {
			b.t.Error("fixture authorization response cleanup failed")
		}
	}()
	if res.StatusCode != 303 {
		body, _ := io.ReadAll(res.Body)
		b.t.Fatalf("broker rejected actual authorization request: %d %s", res.StatusCode, body)
	}
	u, err := url.Parse(res.Header.Get("Location"))
	if err != nil {
		b.t.Fatal(err)
	}
	return u.RequestURI()
}

// finish exchanges a callback and requires the fixed workspace redirect.
func (b *browserFixture) finish(callback string) {
	b.t.Helper()
	s, body, h := b.request("GET", callback, nil, "")
	if s != 303 || h.Get("Location") != "/portal/?lang=da" {
		b.t.Fatalf("callback=%d %s %s", s, h.Get("Location"), body)
	}
}

// cookie returns the opaque session cookie, never a browser-selected identity.
func (b *browserFixture) cookie() *http.Cookie {
	b.t.Helper()
	u, _ := url.Parse(b.site.URL)
	for _, c := range b.client.Jar.Cookies(u) {
		if c.Name == "__Host-portal_session" {
			return c
		}
	}
	b.t.Fatal("opaque session cookie missing")
	return nil
}

func TestBrowserSessionDurabilityAndLogout(t *testing.T) {
	b := newBrowserFixture(t)
	callback := b.startInvited("client-a", "client-a", "client")
	preauth := b.cookie().Value
	b.finish(callback)
	authenticated := b.cookie().Value
	if authenticated == preauth {
		t.Fatal("authentication did not rotate the session")
	}
	s, body, _ := b.request("GET", "/portal/?lang=da", nil, "")
	if s != 200 || !strings.Contains(body, "Din kundeportal") || !strings.Contains(body, "client-a") || strings.Contains(body, "Operatør") {
		t.Fatalf("signed-in client page wrong: %d %s", s, body)
	}
	if strings.Contains(authenticated, "client-a") || strings.Contains(authenticated, b.f.issuer) {
		t.Fatal("identity leaked into cookie")
	}
	// A separately constructed application and pool reads the durable session.
	b.reconnect(b.f.ctx)
	s, _, _ = b.request("GET", "/portal/", nil, "")
	if s != 200 {
		t.Fatal("session lost after application restart")
	}
	token := b.csrf("/portal/")
	s, _, _ = b.request("POST", "/portal/logout", url.Values{"csrf_token": {token}}, b.site.URL)
	if s != http.StatusOK {
		t.Fatalf("logout=%d", s)
	}
	u, _ := url.Parse(b.site.URL)
	b.client.Jar.SetCookies(u, []*http.Cookie{{Name: "__Host-portal_session", Value: authenticated, Path: "/", Secure: true}})
	s, _, _ = b.request("GET", "/portal/", nil, "")
	if s == 200 {
		t.Fatal("destroyed cookie authenticates after durable logout")
	}
	b.client.Jar.SetCookies(u, []*http.Cookie{{Name: "__Host-portal_session", Value: preauth, Path: "/", Secure: true}})
	s, _, _ = b.request("GET", "/portal/", nil, "")
	if s == 200 {
		t.Fatal("old pre-authentication cookie authenticates")
	}
}

func TestBrowserCallbackIsConsumedBeforeExchange(t *testing.T) {
	b := newBrowserFixture(t)
	callback := b.startInvited("client-a", "client-a", "client")
	u, _ := url.Parse(b.site.URL)
	cookies := b.client.Jar.Cookies(u)
	var successes atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			c := *b.client
			c.Jar = nil
			req, _ := http.NewRequest("GET", b.site.URL+callback, nil)
			for _, cookie := range cookies {
				req.AddCookie(cookie)
			}
			res, err := c.Do(req)
			if err != nil {
				t.Error(err)
				return
			}
			if err := res.Body.Close(); err != nil {
				t.Error("fixture callback response cleanup failed")
			}
			if res.StatusCode == 303 {
				successes.Add(1)
			}
		})
	}
	wg.Wait()
	if successes.Load() != 1 || b.exchanges.Load() != 1 {
		t.Fatalf("successful callbacks=%d exchanges=%d; both must be exactly1", successes.Load(), b.exchanges.Load())
	}
	s, _, _ := b.request("GET", callback, nil, "")
	if s == 303 || b.exchanges.Load() != 1 {
		t.Fatal("replayed callback exchanged code")
	}
}

func TestBrowserInvalidCallbacksNeverExchange(t *testing.T) {
	for _, kind := range []string{"state", "browser", "expired", "broker error", "duplicate code", "duplicate state"} {
		t.Run(kind, func(t *testing.T) {
			b, u, q := startedBrowserAttempt(t)
			switch kind {
			case "state":
				q.Set("state", "wrong")
			case "browser":
				b.client.Jar, _ = cookiejar.New(nil)
			case "expired":
				_, err := b.pool.Exec(b.f.ctx, "UPDATE portal_login_attempts SET expires_at=now()-interval '1 minute'")
				if err != nil {
					t.Fatal(err)
				}
			case "broker error":
				q.Set("error", "access_denied")
			case "duplicate code":
				q.Add("code", "other")
			case "duplicate state":
				q.Add("state", "other")
			}
			s, body, _ := b.request("GET", u.Path+"?"+q.Encode(), nil, "")
			if s != 400 || b.exchanges.Load() != 0 || strings.Contains(body, q.Get("code")) {
				t.Fatalf("invalid %s: status=%d exchanges=%d", kind, s, b.exchanges.Load())
			}
		})
	}
}

func TestBrowserSignedClaimsAndMembership(t *testing.T) {
	for _, kind := range []string{"nonce", "issuer", "audience", "expired token", "uninvited"} {
		t.Run(kind, func(t *testing.T) {
			b := newBrowserFixture(t)
			if kind != "uninvited" {
				b.invite("client-a", "client-a", "client")
			}
			switch kind {
			case "nonce":
				b.configure(map[string]any{"nonce": "wrong"}, false)
			case "issuer":
				b.configure(map[string]any{"iss": "https://other.example.invalid"}, false)
			case "audience":
				b.configure(map[string]any{"aud": "other"}, false)
			case "expired token":
				b.configure(map[string]any{"exp": time.Now().Add(-time.Minute).Unix()}, false)
			}
			callback := b.start()
			// Every refusal looks the same: no page, straight back to a fresh login.
			s, body, h := b.request("GET", callback, nil, "")
			if s != http.StatusSeeOther || h.Get("Location") != b.site.URL+"/portal/signed-out" || strings.Contains(body, "invitation") {
				t.Fatalf("refused identity was not sent back to the login: %d %s", s, h.Get("Location"))
			}
			s, _, _ = b.request("GET", "/portal/", nil, "")
			if s == 200 {
				t.Fatal("invalid identity got durable authority")
			}
		})
	}
}

// TestBrowserRefusalsCannotLoop: an identity that keeps authenticating without
// an invitation (for example through a lasting upstream session) is sent back to
// the login twice, then shown one static page, which also holds at the entry.
func TestBrowserRefusalsCannotLoop(t *testing.T) {
	b := newBrowserFixture(t)
	for round := 1; round <= refusalLimit; round++ {
		s, body, h := b.request("GET", b.start(), nil, "")
		if round < refusalLimit {
			if s != http.StatusSeeOther || h.Get("Location") != b.site.URL+"/portal/signed-out" {
				t.Fatalf("refusal %d did not return to the login: %d %s", round, s, h.Get("Location"))
			}
			// The upstream logout returns here, which starts a fresh login.
			if s, _, h = b.request("GET", "/portal/signed-out", nil, ""); s != http.StatusSeeOther || !strings.HasPrefix(h.Get("Location"), b.broker.URL+"/authorize?") {
				t.Fatalf("signed-out return %d did not start a fresh login: %d", round, s)
			}
			continue
		}
		if s != http.StatusForbidden || h.Get("Location") != "" || !strings.Contains(body, "Portalen kræver en invitation") {
			t.Fatalf("refusal %d did not stop the round trips: %d %s", round, s, h.Get("Location"))
		}
	}
	for _, path := range []string{"/portal/", "/portal/sign-in", "/portal/signed-out"} {
		if s, _, h := b.request("GET", path, nil, ""); s != http.StatusForbidden || h.Get("Location") != "" {
			t.Fatalf("%s restarted a login after the refusal limit: %d %s", path, s, h.Get("Location"))
		}
	}

	englishStatus, englishBody, _ := b.request("GET", "/portal/sign-in?lang=en", nil, "")
	if englishStatus != http.StatusForbidden || !strings.Contains(englishBody, "To sign in with GitHub, choose") ||
		!strings.Contains(englishBody, "<strong>Use another account</strong>") || !strings.Contains(englishBody, "<strong>GitHub</strong>") {
		t.Fatal("English recovery does not explain how to choose GitHub")
	}

	status, body, headers := b.request("GET", "/portal/sign-in?lang=da", nil, "")
	if status != http.StatusForbidden || !strings.Contains(headers.Get("Cache-Control"), "no-store") ||
		!strings.Contains(body, `action="/portal/sign-in/retry?lang=da"`) || !strings.Contains(body, "Log ind med en anden konto") ||
		!strings.Contains(body, "Hvis du bruger GitHub til login") ||
		!strings.Contains(body, "<strong>Brug en anden konto</strong>") || !strings.Contains(body, "<strong>GitHub</strong>") {
		t.Fatal("exhausted sign-in does not offer private, localized recovery")
	}
	token := csrfInput.FindStringSubmatch(body)
	if len(token) != 2 {
		t.Fatal("refusal recovery has no CSRF token")
	}
	retry := url.Values{"csrf_token": {html.UnescapeString(token[1])}}
	if s, _, _ := b.request("POST", "/portal/sign-in/retry?lang=da", retry, "https://unrelated.example.invalid"); s != http.StatusForbidden {
		t.Fatalf("cross-site recovery returned %d", s)
	}
	if s, _, _ := b.request("GET", "/portal/sign-in?lang=da", nil, ""); s != http.StatusForbidden {
		t.Fatalf("cross-site recovery reset refused attempts: %d", s)
	}
	status, body, _ = b.request("POST", "/portal/sign-in/retry?lang=da", retry, b.site.URL)
	if status != http.StatusOK || brokerHandoffAddress(t, body) != b.site.URL+"/portal/signed-out" {
		t.Fatalf("explicit recovery did not return through the configured sign-out path: %d", status)
	}

	b.invite("retry-client", "retry-workspace", "client")
	b.as("retry-client")
	b.finish(b.startAt("/portal/signed-out"))
	if s, page, _ := b.request("GET", "/portal/?lang=da", nil, ""); s != http.StatusOK || !strings.Contains(page, "retry-workspace") {
		t.Fatalf("the invited account did not enter its own workspace after retry: %d", s)
	}
	exchanges := b.exchanges.Load()
	if s, _, h := b.request("GET", "/portal/sign-in?lang=da", nil, ""); s != http.StatusSeeOther || h.Get("Location") != "/portal/?lang=da" {
		t.Fatalf("valid session did not return directly to the portal: %d %s", s, h.Get("Location"))
	}
	status, body, headers = b.request("POST", "/portal/sign-in/retry?lang=da",
		url.Values{"csrf_token": {b.csrf("/portal/?lang=da")}}, b.site.URL)
	if status != http.StatusOK || headers.Get("Location") != "" || brokerHandoffAddress(t, body) != "/portal/sign-in?lang=da" {
		t.Fatalf("recovery signed out a current member: %d", status)
	}
	if b.exchanges.Load() != exchanges {
		t.Fatal("returning with a valid portal session contacted the identity provider")
	}
}

func TestBrowserExpiredRefusalStartsWithNativeNavigation(t *testing.T) {
	b := newBrowserFixture(t)
	var refusalPage string
	for range refusalLimit {
		_, refusalPage, _ = b.request("GET", b.start(), nil, "")
	}
	csrf := csrfInput.FindStringSubmatch(refusalPage)
	if len(csrf) != 2 {
		t.Fatal("the open refusal page did not have a recovery form token")
	}
	if _, err := b.pool.Exec(t.Context(), "UPDATE portal_sessions SET expiry=now()-interval '1 minute'"); err != nil {
		t.Fatal(err)
	}
	form := url.Values{"csrf_token": {html.UnescapeString(csrf[1])}}
	status, body, headers := b.request("POST", "/portal/sign-in/retry?lang=da", form, b.site.URL)
	if status != http.StatusOK || headers.Get("Location") != "" {
		t.Fatalf("expired refusal redirected the form POST: %d", status)
	}
	target := brokerHandoffAddress(t, body)
	if target != "/portal/sign-in?lang=da" || brokerHandoffRefreshAddress(t, body) != target {
		t.Fatal("expired refusal did not offer the same automatic and accessible sign-in navigation")
	}
	if !strings.Contains(body, `href="/portal/sign-in?lang=en"`) {
		t.Fatal("the handoff's language link points outside the safe sign-in entry")
	}
	status, _, headers = b.request("GET", target, nil, "")
	if status != http.StatusSeeOther || !strings.HasPrefix(headers.Get("Location"), b.broker.URL+"/authorize?") {
		t.Fatalf("the separate navigation did not start a fresh sign-in: %d", status)
	}
}

// TestBrowserUpstreamLogout: with the upstream logout configured, a refusal ends
// the upstream session before the fresh login, and sign-out ends both sessions
// and lands on the public site.
func TestBrowserUpstreamLogout(t *testing.T) {
	b := newBrowserFixture(t)
	if err := b.svc.LinkUpstreamLogout("https://accounts.example.invalid/oidc/v1/end_session", "broker-upstream"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][2]string{{"http://accounts.example.invalid/end", "c"}, {"https://accounts.example.invalid/end?x=1", "c"}, {"https://accounts.example.invalid/end", ""}, {"https://accounts.example.invalid/end", "a b"}} {
		if err := b.svc.LinkUpstreamLogout(bad[0], bad[1]); !errors.Is(err, ErrDenied) {
			t.Fatalf("unsafe upstream logout %q accepted", bad)
		}
	}
	s, _, h := b.request("GET", b.start(), nil, "")
	u, err := url.Parse(h.Get("Location"))
	if s != http.StatusSeeOther || err != nil || u.Scheme+"://"+u.Host+u.Path != "https://accounts.example.invalid/oidc/v1/end_session" ||
		u.Query().Get("client_id") != "broker-upstream" || u.Query().Get("post_logout_redirect_uri") != b.site.URL+"/portal/signed-out" {
		t.Fatalf("refusal did not end the upstream session first: %d %s", s, h.Get("Location"))
	}
	b.invite("client-a", "client-a", "client")
	b.finish(b.start())
	token := b.csrf("/portal/?lang=da")
	s, body, _ := b.request("POST", "/portal/logout?lang=da", url.Values{"csrf_token": {token}}, b.site.URL)
	if s != http.StatusOK {
		t.Fatalf("sign-out status=%d", s)
	}
	out, err := url.Parse(brokerHandoffRefreshAddress(t, body))
	if err != nil || out.Host != "accounts.example.invalid" || out.Query().Get("client_id") != "broker-upstream" || out.Query().Get("post_logout_redirect_uri") != b.site.URL+"/" || brokerHandoffAddress(t, body) != out.String() {
		t.Fatalf("sign-out did not end the upstream session on the way to the site: %v", out)
	}
	if s, _, _ = b.request("GET", "/portal/contact?lang=da", nil, ""); s == http.StatusOK {
		t.Fatal("sign-out kept the portal session")
	}
}

func TestBrowserCurrentRevocationExpiryAndIsolation(t *testing.T) {
	b := newBrowserFixture(t)
	b.finish(b.startInvited("client-a", "client-a", "client"))
	for _, path := range []string{"/portal/?client_id=client-b&role=operator", "/portal/operator"} {
		s, body, _ := b.request("GET", path, nil, "")
		if path == "/portal/operator" && s != 403 {
			t.Fatal("client got operator route")
		}
		if strings.Contains(body, "client-b") || strings.Contains(body, "Operatør") {
			t.Fatal("browser selected identity/authority")
		}
	}
	if err := b.svc.Revoke(b.f.ctx, b.f.issuer, "client-a"); err != nil {
		t.Fatal(err)
	}
	s, _, _ := b.request("GET", "/portal/", nil, "")
	if s == 200 {
		t.Fatal("current revocation ignored")
	}
	// An explicitly provisioned operator is distinct from token groups.
	b.mu.Lock()
	b.subject = "operator"
	b.mu.Unlock()
	b.finish(b.startInvited("operator", "operator-client", "operator"))
	s, body, _ := b.request("GET", "/portal/operator?lang=da", nil, "")
	if s != 200 || !strings.Contains(body, "Operatør") {
		t.Fatal("explicit operator denied")
	}
	_, err := b.pool.Exec(b.f.ctx, "UPDATE portal_sessions SET expiry=now()-interval '1 minute'")
	if err != nil {
		t.Fatal(err)
	}
	s, _, _ = b.request("GET", "/portal/", nil, "")
	if s == 200 {
		t.Fatal("expired durable session accepted")
	}
	for _, lang := range []struct{ code, title string }{
		{"en", "Sign in to continue"},
		{"da", "Log ind for at åbne siden"},
	} {
		status, body, _ := b.request("GET", "/portal/operator?lang="+lang.code, nil, "")
		if status != http.StatusForbidden || !strings.Contains(body, "<h1>"+lang.title+"</h1>") ||
			!strings.Contains(body, `href="/portal/sign-in?lang=`+lang.code+`"`) || strings.Contains(body, "operator-client") {
			t.Fatalf("expired operator session lacks shared sign-in recovery (%s), status=%d", lang.code, status)
		}
	}
}

func TestBrowserCSRFAndClosedFlags(t *testing.T) {
	b := newBrowserFixture(t)
	b.finish(b.startInvited("client-a", "client-a", "client"))
	token := b.csrf("/portal/?lang=da")
	// Sign-in is a plain navigation now; no form starts or replays a login.
	if s, _, _ := b.request("POST", "/portal/sign-in", url.Values{"csrf_token": {token}}, b.site.URL); s == http.StatusOK || s == http.StatusSeeOther {
		t.Fatalf("a POST started a login: %d", s)
	}
	for _, path := range []string{"/portal/logout"} {
		for _, kind := range []string{"missing token", "bad token", "missing metadata", "unsafe origin"} {
			t.Run(path+kind, func(t *testing.T) {
				form := url.Values{"csrf_token": {token}}
				origin := b.site.URL
				switch kind {
				case "missing token":
					form.Del("csrf_token")
				case "bad token":
					form.Set("csrf_token", "bad")
				case "missing metadata":
					origin = ""
					form.Del("csrf_token")
				case "unsafe origin":
					origin = "https://other.example.invalid"
				}
				s, _, _ := b.request("POST", path, form, origin)
				if s != 403 {
					t.Fatalf("CSRF %s %s accepted: %d", path, kind, s)
				}
			})
		}
	}
	for _, value := range []any{false, nil, "true"} {
		setFlag(t, b.flags, value)
		for _, path := range []string{"/portal/", "/portal/sign-in", "/portal/signed-out", "/portal/callback?code=x&state=y", "/portal/operator", "/portal/logout"} {
			s, _, h := b.request("GET", path, nil, "")
			if s != 404 || len(h.Values("Set-Cookie")) != 0 {
				t.Fatalf("closed flag exposed %s: %d", path, s)
			}
		}
		s, _, _ := b.request("POST", "/portal/sign-in", url.Values{"csrf_token": {token}}, b.site.URL)
		if s != 404 {
			t.Fatal("closed flag exposed mutation")
		}
	}
}

func TestBrowserCodeExchangeDoesNotFollowRedirects(t *testing.T) {
	b := newBrowserFixture(t)
	b.configure(nil, true)
	s, _, _ := b.request("GET", b.startInvited("client-a", "client-a", "client"), nil, "")
	if s != 400 || b.unexpectedExchanges.Load() != 0 {
		t.Fatalf("code exchange followed a redirect: status=%d unexpected_requests=%d", s, b.unexpectedExchanges.Load())
	}
}

// TestBrowserFixtureConcurrentConfiguration exercises both shared token settings
// against real concurrent TLS requests, rather than only sequential test setup.
func TestBrowserFixtureConcurrentConfiguration(t *testing.T) {
	b := newBrowserFixture(t)
	stop := make(chan struct{})
	var writers sync.WaitGroup
	writers.Go(func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
				b.configure(map[string]any{"nonce": "synthetic"}, i%2 == 0)
			}
		}
	})
	defer func() { close(stop); writers.Wait() }()
	client := b.broker.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	for range 128 {
		res, err := client.PostForm(b.broker.URL+"/token", url.Values{})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, res.Body)
		_ = res.Body.Close()
		if res.StatusCode != 400 && res.StatusCode != 307 {
			t.Fatalf("unexpected synthetic token response: %d", res.StatusCode)
		}
	}
}

func TestBrowserMissingOrInvalidConfigurationHasNoHandler(t *testing.T) {
	b := newBrowserFixture(t)
	for _, callback := range []string{"http://example.invalid/portal/callback", "https://example.invalid/other", "https://user@example.invalid/portal/callback", "https://example.invalid/portal/callback?return_to=x", "https://example.invalid/portal/callback#x"} {
		if h, err := b.svc.Browser(callback, "synthetic-secret"); err == nil || h != nil {
			t.Errorf("invalid fixed callback admitted: %s", callback)
		}
	}
	for _, svc := range []*Foundation{nil, New(nil, b.f.broker, b.flags.NewClient()), New(b.pool, nil, b.flags.NewClient())} {
		if h, err := svc.Browser(b.site.URL+"/portal/callback", "synthetic-secret"); err == nil || h != nil {
			t.Fatal("incomplete configuration registered routes")
		}
	}
	if h, err := b.svc.Browser(b.site.URL+"/portal/callback", ""); err == nil || h != nil {
		t.Fatal("missing secret registered routes")
	}
	for _, issuer := range []string{"%", "http://example.invalid", "https://user@example.invalid", "https://example.invalid?x=1", "https://example.invalid#x"} {
		broker := *b.f.broker
		broker.issuer = issuer
		if h, err := New(b.pool, &broker, b.flags.NewClient()).Browser(b.site.URL+"/portal/callback", "synthetic-secret"); err == nil || h != nil {
			t.Errorf("invalid broker policy admitted: %s", issuer)
		}
	}
	pool, err := pgxpool.New(b.f.ctx, b.pool.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	pool.Close()
	if h, err := New(pool, b.f.broker, b.flags.NewClient()).Browser(b.site.URL+"/portal/callback", "synthetic-secret"); err == nil || h != nil {
		t.Fatal("invalid durable store registered routes")
	}
}

func TestBrowserTwoClientsKeepTheirServerOwnedWorkspace(t *testing.T) {
	b := newBrowserFixture(t)
	b.finish(b.startInvited("client-a", "client-a", "client"))
	clientA := b.client
	clientB := *clientA
	clientB.Jar, _ = cookiejar.New(nil)
	b.client = &clientB
	b.mu.Lock()
	b.subject = "client-b"
	b.mu.Unlock()
	b.finish(b.startInvited("client-b", "client-b", "client"))
	for _, tc := range []struct {
		client     *http.Client
		own, other string
	}{{clientA, "client-a", "client-b"}, {&clientB, "client-b", "client-a"}} {
		b.client = tc.client
		s, body, _ := b.request("GET", "/portal/?client_id="+tc.other+"&subject="+tc.other+"&role=operator", nil, "")
		if s != 200 || !strings.Contains(body, tc.own) || strings.Contains(body, tc.other) {
			t.Fatal("client selected another identity or workspace")
		}
		s, _, _ = b.request("GET", "/portal/operator", nil, "")
		if s != 403 {
			t.Fatal("broker operator groups or browser role became authority")
		}
	}
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_workspaces(id)
 VALUES ('client-a'),('client-b') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_workspace_settings(workspace_id,display_name)
 VALUES ('client-a','Spruce & Pine'),('client-b','Birch & Ash')`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		client                *http.Client
		otherID, own, foreign string
		lang                  string
	}{
		{clientA, "client-b", "Spruce &amp; Pine", "Birch &amp; Ash", "en"},
		{&clientB, "client-a", "Birch &amp; Ash", "Spruce &amp; Pine", "da"},
	} {
		b.client = tc.client
		s, body, _ := b.request(http.MethodGet, "/portal/?lang="+tc.lang+"&client_id="+tc.otherID, nil, "")
		if s != http.StatusOK || !strings.Contains(body, "<strong>"+tc.own+"</strong>") || strings.Contains(body, tc.foreign) {
			t.Fatalf("%s homepage did not show only the signed-in customer's saved workspace name", tc.lang)
		}
	}
}

func TestBrowserErrorsPreserveChosenLanguage(t *testing.T) {
	b, u, q := startedBrowserAttempt(t)
	q.Set("state", "incorrect")
	u.RawQuery = q.Encode()
	s, body, _ := b.request("GET", u.RequestURI(), nil, "")
	if s != 400 || !strings.Contains(body, `lang="da"`) || !strings.Contains(body, "Login tog for lang tid eller blev afbrudt") {
		t.Fatal("Danish sign-in failure switched language")
	}
}

// callbackURL is the portal callback registered with the synthetic broker.
func (b *browserFixture) callbackURL() string {
	if b.callbackPath == "" {
		return b.site.URL + "/portal/callback"
	}
	return b.site.URL + b.callbackPath
}

// TestBrowserSignInKeepsSessionWhenLookupFails: a failed membership lookup is
// not a missing membership, so opening sign-in shows the unavailable page and
// keeps the member's session instead of starting a new login.
func TestBrowserSignInKeepsSessionWhenLookupFails(t *testing.T) {
	b := newBrowserFixture(t)
	b.finish(b.startInvited("client-a", "client-a", "client"))
	migrator := migrationDB(t)
	if _, err := migrator.Exec(b.f.ctx, "REVOKE SELECT ON portal_memberships FROM portal_runtime"); err != nil {
		t.Fatal(err)
	}
	status, _, headers := b.request("GET", "/portal/sign-in?lang=da", nil, "")
	if _, err := migrator.Exec(b.f.ctx, "GRANT SELECT ON portal_memberships TO portal_runtime"); err != nil {
		t.Fatal(err)
	}
	if status != http.StatusServiceUnavailable || headers.Get("Location") != "" {
		t.Fatalf("a failed lookup started a new login: %d %s", status, headers.Get("Location"))
	}
	if status, _, _ = b.request("GET", "/portal/?lang=da", nil, ""); status != http.StatusOK {
		t.Fatalf("a failed lookup cleared the member's session: %d", status)
	}
}

// TestBrowserSignInReturnsToTheRequest: a link to a request, such as the one in an
// offer email, survives signing in. Nothing else a link names becomes a destination.
func TestBrowserSignInReturnsToTheRequest(t *testing.T) {
	b := acceptanceFixture(t)
	b.signOut()
	path := "/portal/requests/" + proposalRequestID
	status, body, _ := b.request("GET", path+"?lang=da", nil, "")
	if status != http.StatusForbidden || !strings.Contains(body, `href="/portal/sign-in?lang=da&amp;request=`+proposalRequestID+`"`) {
		t.Fatalf("the sign-in page does not lead back to the request: %d", status)
	}
	signIn := "/portal/sign-in?lang=da&request="
	if status, _, h := b.request("GET", b.startAt(signIn+proposalRequestID), nil, ""); status != http.StatusSeeOther || h.Get("Location") != path+"?lang=da" {
		t.Fatalf("sign-in ended at %q, %d", h.Get("Location"), status)
	}
	if status, _, h := b.request("GET", signIn+proposalRequestID, nil, ""); status != http.StatusSeeOther || h.Get("Location") != path+"?lang=da" {
		t.Fatalf("a signed-in member ended at %q, %d", h.Get("Location"), status)
	}
	for _, other := range []string{"//attacker.example.invalid", "../operator", proposalRequestID + "/edit", "https://attacker.example.invalid"} {
		if _, _, h := b.request("GET", signIn+url.QueryEscape(other), nil, ""); h.Get("Location") != "/portal/?lang=da" {
			t.Fatalf("%q led to %q", other, h.Get("Location"))
		}
		b.signOut()
		b.finish(b.startAt(signIn + url.QueryEscape(other)))
	}
}

// TestOperatorSignInReturnsToTheRequest: a link in an email to the operator opens the
// request after signing in, also when the operator is already signed in.
func TestOperatorSignInReturnsToTheRequest(t *testing.T) {
	b := acceptanceFixture(t)
	b.signOut()
	path := "/portal/operator/requests/" + proposalRequestID
	signIn := "/portal/sign-in?lang=da&request=" + proposalRequestID
	status, body, _ := b.request("GET", path+"?lang=da", nil, "")
	if status != http.StatusForbidden || !strings.Contains(body, `href="`+strings.ReplaceAll(signIn, "&", "&amp;")+`"`) {
		t.Fatalf("the sign-in page does not lead back to the operator's request: %d", status)
	}
	b.as("proposal-operator")
	for _, link := range []string{b.startAt(signIn), signIn} {
		status, _, h := b.request("GET", link, nil, "")
		if status != http.StatusSeeOther || h.Get("Location") != path+"?lang=da" {
			t.Fatalf("the operator ended at %q, %d", h.Get("Location"), status)
		}
	}
	if status, _, _ := b.request("GET", path+"?lang=da", nil, ""); status != http.StatusOK {
		t.Fatalf("the operator's request answered %d", status)
	}
}

// TestBrowserSignInToAnUnreadableRequestGoesHome: a customer who still has to choose
// a workspace, or whose current one does not hold the request, lands on the home
// page, where they can go on, and not on a refusal.
func TestBrowserSignInToAnUnreadableRequestGoesHome(t *testing.T) {
	b := acceptanceFixture(t)
	b.signOut()
	signIn := "/portal/sign-in?lang=da&request=" + proposalRequestID
	for name, workspaces := range map[string][]string{"two-invitations": {"first-workspace", "second-workspace"}, "other-workspace": {"third-workspace"}} {
		subject := customeridentity.DexSubject(name, customeridentity.ZitadelConnectorID)
		b.as(subject)
		for _, workspace := range workspaces {
			b.invite(subject, workspace, "client")
		}
		b.finish(b.startAt(signIn))
		if status, _, _ := b.request("GET", "/portal/?lang=da", nil, ""); status != http.StatusOK {
			t.Fatalf("%s: the home page answered %d", name, status)
		}
		b.signOut()
	}
}

// TestBrowserInterruptedSignInSaysSo: an attempt that ran out is not a missing
// invitation, and an invited customer must not be told that it is.
func TestBrowserInterruptedSignInSaysSo(t *testing.T) {
	b := newBrowserFixture(t)
	b.finish(b.startInvited("client-a", "client-a", "client"))
	b.signOut()
	callback := b.start()
	if _, err := b.pool.Exec(b.f.ctx, `DELETE FROM portal_login_attempts`); err != nil {
		t.Fatal(err)
	}
	status, body, _ := b.request("GET", callback, nil, "")
	if status != http.StatusBadRequest || !strings.Contains(body, "Login tog for lang tid eller blev afbrudt. Log ind igen.") ||
		strings.Contains(body, "invitation") || !strings.Contains(body, `href="/portal/sign-in?lang=da"`) {
		t.Fatalf("an interrupted sign-in is not explained: %d", status)
	}
	b.finish(b.start())
}

func mustPage(t *testing.T, b *browserFixture, path string) string {
	t.Helper()
	status, page, _ := b.request(http.MethodGet, path, nil, "")
	if status != http.StatusOK {
		t.Fatalf("%s: %d", path, status)
	}
	return page
}

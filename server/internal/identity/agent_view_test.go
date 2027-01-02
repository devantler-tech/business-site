package identity

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
)

// Every page of the operator area and the company workspace is either an agent
// view or excluded with a reason, so a new page cannot be forgotten either way.
func TestMachineViewCoversEveryOperatorAndCompanyPage(t *testing.T) {
	routes, err := (&browser{foundation: &Foundation{}}).routes()
	if err != nil {
		t.Fatal(err)
	}
	want := map[routeAudience]agentViewArea{operatorAudience: agentViewOperator, companyCustomerAudience: agentViewCompany}
	for pattern, audience := range routes.audiences {
		area, viewable := want[audience]
		method, path, _ := strings.Cut(pattern, " ")
		if !viewable || method != http.MethodGet || strings.HasPrefix(path, operatorAPIRoot) {
			if listed, ok := agentViewPages[pattern]; ok {
				t.Errorf("agent view lists %s, which is not an operator or company page (audience %d, area %d)", pattern, audience, listed)
			}
			continue
		}
		listed, ok := agentViewPages[pattern]
		_, excluded := agentViewExclusions[pattern]
		switch {
		case ok && excluded:
			t.Errorf("%s is both an agent view and excluded", pattern)
		case !ok && !excluded:
			t.Errorf("%s is an operator or company page that agent views neither list nor exclude", pattern)
		case ok && listed != area:
			t.Errorf("%s is listed in agent area %d, but its route belongs to area %d", pattern, listed, area)
		}
	}
	for pattern := range agentViewPages {
		if _, ok := routes.audiences[pattern]; !ok {
			t.Errorf("agent view lists %s, which is not a route", pattern)
		}
	}
	for pattern, reason := range agentViewExclusions {
		if _, ok := routes.audiences[pattern]; !ok || reason == "" {
			t.Errorf("agent view excludes %s, which is not a route or has no reason", pattern)
		}
	}
}

// The view grant stands alone: an identity that views pages holds nothing else,
// and the closed catalogue still refuses unknown, repeated and money grants.
func TestMachineViewGrantIsDedicated(t *testing.T) {
	issuer := "https://dex.example.test"
	subject := customeridentity.DexSubject(fixtureAgentAudience, "")
	for _, policy := range []struct {
		name   string
		grants []string
		valid  bool
	}{
		{"view only", []string{agentPortalView}, true},
		{"view twice", []string{agentPortalView, agentPortalView}, false},
		{"view and write", []string{agentPortalView, "invitations.create"}, false},
		{"view and offer drafts", []string{agentPortalView, agentOfferDraftRead}, false},
		{"view and refund", []string{agentPortalView, "payments.refund"}, false},
		{"view and delete", []string{agentPortalView, "customers.delete"}, false},
		{"unknown view", []string{"portal.view.all"}, false},
	} {
		t.Run(policy.name, func(t *testing.T) {
			wantAgentPolicyAdmission(t, agentSubject{Issuer: issuer, Subject: subject, Grants: policy.grants}, policy.valid)
		})
	}
}

// wantAgentPolicyAdmission checks whether startup admits a policy that holds only this machine.
func wantAgentPolicyAdmission(t *testing.T, machine agentSubject, valid bool) {
	t.Helper()
	raw, err := json.Marshal([]agentSubject{machine})
	if err != nil {
		t.Fatal(err)
	}
	if allowed := ValidateAgents(machine.Issuer, "portal", fixtureAgentAudience, string(raw)) == nil; allowed != valid {
		t.Fatalf("policy admission = %t, want %t", allowed, valid)
	}
}

// agentViewNoGrants is a verified machine that holds no grant at all.
var agentViewNoGrants = customeridentity.DexSubject("machine-without-grants", "")

const (
	agentViewCustomerRequest = "CCCCCCCCCCCCCCCCCCCCCCCCCC"
	agentViewCompanyRequest  = "DDDDDDDDDDDDDDDDDDDDDDDDDD"
)

// agentViewSecrets is fictional customer data no agent page may show.
var agentViewSecrets = []string{
	"Fictional bakery storefront", "hostile-brief", "Bo Fictional", "bo@example.test", "Fictional Bakery ApS",
	"Fictional company website", "Rebuild the fictional company website", "Ada Fictional", "ada@example.test",
}

// agentViewFixture is an operator who has opened the company workspace once, one
// customer request and one company request, each with a saved contact.
func agentViewFixture(t *testing.T) (*browserFixture, string) {
	t.Helper()
	b := newCompanyOperatorFixture(t)
	grantCompanyWorkspaceFixture(t)
	const overview = "/portal/operator?lang=en"
	if status, _, _ := b.request(http.MethodPost, "/portal/company/enter?lang=en", url.Values{"csrf_token": {b.csrf(overview)}}, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the operator could not open the company workspace: %d", status)
	}
	if status, _, _ := b.request(http.MethodPost, "/portal/company/leave?lang=en", url.Values{"csrf_token": {b.csrf("/portal/?lang=en")}}, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the operator could not leave the company workspace: %d", status)
	}
	seedTriageRequest(t, b, agentViewCustomerRequest, "Fictional bakery storefront", time.Now().Add(-time.Hour))
	for _, seed := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief,submitted_at)
 VALUES($1,$2,$1,'website','Fictional company website','Rebuild the fictional company website with its own booking page.',now())`,
			[]any{agentViewCompanyRequest, operatorWorkspace}},
		{`INSERT INTO portal_contacts(client_id,name,email,company,revision) VALUES($1,$2,$3,$4,1)`,
			[]any{"private-client-key", "Bo Fictional", "bo@example.test", "Fictional Bakery ApS"}},
		{`INSERT INTO portal_contacts(client_id,name,email,company,revision) VALUES($1,$2,$3,'',1)`,
			[]any{operatorWorkspace, "Ada Fictional", "ada@example.test"}},
	} {
		if _, err := b.pool.Exec(t.Context(), seed.sql, seed.args...); err != nil {
			t.Fatal(err)
		}
	}
	// One viewer and one verified machine that holds no grant at all.
	subject := customeridentity.DexSubject(fixtureAgentAudience, "")
	raw, err := json.Marshal([]agentSubject{
		{Issuer: b.f.issuer, Subject: subject, Grants: []string{agentPortalView}},
		{Issuer: b.f.issuer, Subject: agentViewNoGrants},
	})
	if err != nil || b.svc.LinkAgents(b.f.ctx, fixtureAgentAudience, string(raw)) != nil {
		t.Fatal("configure synthetic machines")
	}
	return b, fixtureAgentToken(t, b, subject)
}

func (b *browserFixture) agentViewCounts() (sessions, memberships, audit int) {
	b.t.Helper()
	if err := b.pool.QueryRow(b.t.Context(), `SELECT (SELECT count(*) FROM portal_sessions), (SELECT count(*) FROM portal_memberships),
 (SELECT count(*) FROM portal_operator_audit WHERE actor_kind='agent' AND action='portal.view')`).Scan(&sessions, &memberships, &audit); err != nil {
		b.t.Fatal(err)
	}
	return sessions, memberships, audit
}

// nonAgentAuditRows counts every audit row an operator or other actor wrote.
func (b *browserFixture) nonAgentAuditRows() int {
	b.t.Helper()
	var rows int
	if err := b.pool.QueryRow(b.t.Context(), `SELECT count(*) FROM portal_operator_audit WHERE actor_kind<>'agent'`).Scan(&rows); err != nil {
		b.t.Fatal(err)
	}
	return rows
}

// agentViewPause holds the first identity check a bound agent view makes inside
// its page, after the server selected the membership it reads with. The flags are
// the fixture's own; only that one evaluation waits.
type agentViewPause struct {
	openfeature.FeatureProvider
	paused           atomic.Bool
	blocked, release chan struct{}
}

func (p *agentViewPause) BooleanEvaluation(ctx context.Context, key string, fallback bool, evaluation openfeature.FlattenedContext) openfeature.BoolResolutionDetail {
	if key == "portal-identity" && agentViewerFrom(ctx) != nil && p.paused.CompareAndSwap(false, true) {
		close(p.blocked)
		select {
		case <-p.release:
		case <-ctx.Done():
		}
	}
	return p.FeatureProvider.BooleanEvaluation(ctx, key, fallback, evaluation)
}

func pauseAgentView(t *testing.T, b *browserFixture) *agentViewPause {
	t.Helper()
	flags := map[string]memprovider.InMemoryFlag{}
	for _, name := range append(acceptanceFlagNames(), "portal-internal-ordering", "portal-invoice-billing") {
		flags[name] = memprovider.InMemoryFlag{Key: name, State: memprovider.Enabled, DefaultVariant: "on", Variants: map[string]any{"on": true}}
	}
	p := &agentViewPause{FeatureProvider: memprovider.NewInMemoryProvider(flags), blocked: make(chan struct{}), release: make(chan struct{})}
	if err := b.flags.SetProviderAndWait(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	return p
}

// pausedAgentView sends one agent view of the company home page, runs change while
// the page is held after its membership was selected, and returns the answer.
func pausedAgentView(t *testing.T, b *browserFixture, token string, change func()) (int, http.Header) {
	t.Helper()
	pause := pauseAgentView(t, b)
	type answer struct {
		status  int
		headers http.Header
	}
	answers := make(chan answer, 1)
	go func() {
		r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, b.site.URL+"/portal/?lang=en", nil)
		if err != nil {
			answers <- answer{}
			return
		}
		r.Header.Set("Authorization", "Bearer "+token)
		res, err := agentClient(b).Do(r)
		if err != nil {
			answers <- answer{}
			return
		}
		_, _ = io.Copy(io.Discard, res.Body)
		_ = res.Body.Close()
		answers <- answer{res.StatusCode, res.Header}
	}()
	select {
	case <-pause.blocked:
	case <-time.After(10 * time.Second):
		t.Fatal("the agent view never reached its page's identity check")
	}
	change()
	close(pause.release)
	got := <-answers
	return got.status, got.headers
}

// An agent view that loses its selected membership mid-page is refused where a
// person would be sent to sign in: no login attempt and no identity provider.
func TestMachineViewNeverStartsASignIn(t *testing.T) {
	b, token := agentViewFixture(t)
	attempts := func() int {
		var rows int
		if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_login_attempts`).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		return rows
	}
	before := attempts()
	status, headers := pausedAgentView(t, b, token, func() {
		fixtureExec(t, migrationDB(t), "UPDATE portal_memberships SET revoked=true WHERE client_id=$1 AND role='client'", operatorWorkspace)
	})
	if after := attempts(); after != before {
		t.Fatalf("an agent view started %d login attempts", after-before)
	}
	if headers.Get("Location") != "" || status == http.StatusOK || status == http.StatusSeeOther {
		t.Fatalf("an agent view without its membership answered %d to %q", status, headers.Get("Location"))
	}
}

// A view whose token expires while its page renders is still recorded.
func TestMachineViewRecordsAViewWhoseTokenExpiresMidPage(t *testing.T) {
	b, _ := agentViewFixture(t)
	expires := time.Now().Add(3 * time.Second).Truncate(time.Second)
	token := b.f.token(t, customeridentity.DexSubject(fixtureAgentAudience, ""), "", map[string]any{"aud": fixtureAgentAudience, "exp": expires.Unix()})
	_, _, audited := b.agentViewCounts()
	status, _ := pausedAgentView(t, b, token, func() {
		time.Sleep(time.Until(expires) + 200*time.Millisecond)
	})
	if status != http.StatusServiceUnavailable {
		t.Fatalf("a view whose token expired mid-page answered %d", status)
	}
	if _, _, after := b.agentViewCounts(); after != audited+1 {
		t.Fatalf("a view whose token expired mid-page wrote %d audit rows", after-audited)
	}
}

// An agent loads every listed page with the operator's templates and switches,
// sees placeholders instead of customer data, and leaves no session or membership.
func TestMachineViewRendersOperatorAndCompanyPagesRedacted(t *testing.T) {
	b, token := agentViewFixture(t)
	sessions, memberships, audited := b.agentViewCounts()
	// Only agents act between the two snapshots, so any other row is misattributed.
	humans := b.nonAgentAuditRows()
	views := 0
	operatorViews := map[string]int{}
	for pattern, area := range agentViewPages {
		path := strings.TrimPrefix(pattern, "GET ")
		path = strings.TrimSuffix(path, "{$}")
		id := agentViewCustomerRequest
		if area == agentViewCompany {
			id = agentViewCompanyRequest
		}
		path = strings.ReplaceAll(path, "{id}", id) + "?lang=en"
		status, body, headers := agentRequest(t, b, agentClient(b), http.MethodGet, path, token)
		views++
		switch {
		case area == agentViewOperator:
			operatorViews[path] = status
		case status != http.StatusOK && status != http.StatusNotFound:
			t.Errorf("agent view of %s answered %d", path, status)
		}
		if headers.Get("Set-Cookie") != "" || headers.Get("Cache-Control") != "no-store" {
			t.Errorf("agent view of %s set a cookie or allowed caching", path)
		}
		for _, secret := range agentViewSecrets {
			if strings.Contains(body, secret) {
				t.Errorf("agent view of %s showed customer data %q", path, secret)
			}
		}
	}
	for path, placeholders := range map[string][]string{
		"/portal/operator/requests?lang=en":                                  {agentPlaceholders[agentFreeText]},
		"/portal/operator/requests/" + agentViewCustomerRequest + "?lang=en": {agentPlaceholders[agentFreeText]},
		"/portal/requests?lang=en":                                           {agentPlaceholders[agentFreeText], agentPlaceholders[agentName]},
		"/portal/requests/" + agentViewCompanyRequest + "?lang=en":           {agentPlaceholders[agentFreeText]},
		"/portal/contact?lang=en":                                            {agentPlaceholders[agentName], agentPlaceholders[agentEmail]},
	} {
		status, body, _ := agentRequest(t, b, agentClient(b), http.MethodGet, path, token)
		views++
		if status != http.StatusOK {
			t.Errorf("agent view of %s answered %d", path, status)
		}
		for _, placeholder := range placeholders {
			if !strings.Contains(body, placeholder) {
				t.Errorf("agent view of %s did not show the placeholder %q", path, placeholder)
			}
		}
	}
	if status, _, _ := agentRequest(t, b, agentClient(b), http.MethodHead, "/portal/operator?lang=en", token); status != http.StatusOK {
		t.Errorf("agent HEAD view answered %d", status)
	}
	views++
	afterSessions, afterMemberships, afterAudit := b.agentViewCounts()
	if afterSessions != sessions || afterMemberships != memberships {
		t.Fatalf("agent views created sessions (%d to %d) or memberships (%d to %d)", sessions, afterSessions, memberships, afterMemberships)
	}
	if afterAudit-audited != views {
		t.Fatalf("%d agent views wrote %d audit rows", views, afterAudit-audited)
	}
	if after := b.nonAgentAuditRows(); after != humans {
		t.Fatalf("agent views wrote %d audit rows that are not marked agent", after-humans)
	}
	// The same page answers the agent as it answers the operator's own session.
	for path, status := range operatorViews {
		if own, _, _ := b.request(http.MethodGet, path, nil, ""); status != own {
			t.Errorf("agent view of %s answered %d, the operator %d", path, status, own)
		}
	}
	// The operator's own session still renders real data.
	if page := mustPage(t, b, "/portal/operator/requests?lang=en"); !strings.Contains(page, "Fictional bakery storefront") {
		t.Fatal("redaction changed the operator's own page")
	}
}

// Each refusal answers without the page, never borrows the browser session and,
// once the machine is verified, is recorded as a refused agent view.
func TestMachineViewRefusesAllButReadOnlyListedPages(t *testing.T) {
	b, token := agentViewFixture(t)
	routes, err := (&browser{foundation: &Foundation{}}).routes()
	if err != nil {
		t.Fatal(err)
	}
	var customerPages []string
	for pattern, audience := range routes.audiences {
		if audience == customerAudience && strings.HasPrefix(pattern, "GET ") && !strings.Contains(pattern, "{") {
			customerPages = append(customerPages, strings.TrimPrefix(pattern, "GET "))
		}
	}
	slices.Sort(customerPages)
	customerPage := ""
	if len(customerPages) > 0 {
		customerPage = customerPages[0]
	}
	if customerPage == "" {
		t.Fatal("no customer page to refuse")
	}
	_, _, audited := b.agentViewCounts()
	refusals := []struct {
		name, method, path string
		client             *http.Client
		status             int
	}{
		{"customer workspace page", http.MethodGet, customerPage, agentClient(b), http.StatusForbidden},
		{"write", http.MethodPost, "/portal/requests", agentClient(b), http.StatusForbidden},
		{"write to a listed page", http.MethodPost, "/portal/operator/requests", agentClient(b), http.StatusForbidden},
		{"bearer with session cookie", http.MethodGet, "/portal/operator?lang=en", b.client, http.StatusUnauthorized},
		{"customer search", http.MethodGet, "/portal/operator/requests?q=bakery", agentClient(b), http.StatusForbidden},
		{"audit actor search", http.MethodGet, "/portal/operator/audit?actor=x", agentClient(b), http.StatusForbidden},
		{"agreement download", http.MethodGet, "/portal/requests/" + agentViewCompanyRequest + "/agreement", agentClient(b), http.StatusForbidden},
		{"decline receipt download", http.MethodGet, "/portal/requests/" + agentViewCompanyRequest + "/proposal-decline/1/receipt", agentClient(b), http.StatusForbidden},
		{"sign-in page", http.MethodGet, "/portal/sign-in", agentClient(b), http.StatusForbidden},
		{"unknown page", http.MethodGet, "/portal/no-such-page", agentClient(b), http.StatusNotFound},
	}
	for _, refusal := range refusals {
		status, body, headers := agentRequest(t, b, refusal.client, refusal.method, refusal.path, token)
		if status != refusal.status || strings.Contains(body, "<html") || headers.Get("Set-Cookie") != "" {
			t.Errorf("%s: answered %d, want %d without a page", refusal.name, status, refusal.status)
		}
	}
	_, _, afterAudit := b.agentViewCounts()
	var refused int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_operator_audit WHERE actor_kind='agent' AND action='portal.view' AND outcome='refused'`).Scan(&refused); err != nil {
		t.Fatal(err)
	}
	if afterAudit-audited != len(refusals) || refused != len(refusals) {
		t.Fatalf("%d refusals wrote %d audit rows, %d refused", len(refusals), afterAudit-audited, refused)
	}

	// A viewer holds no API grant, and the API never answers a page grant.
	if status, _, _ := agentRequest(t, b, agentClient(b), http.MethodGet, operatorAPIRoot+"/invitations", token); status != http.StatusForbidden {
		t.Fatalf("a viewer used the operator API: %d", status)
	}

	// Unverifiable bearers are refused even beside a valid operator session, with
	// no audit row: there is no verified actor to record.
	subject := customeridentity.DexSubject(fixtureAgentAudience, "")
	unverifiable := map[string]string{
		"malformed":      "not-a-token",
		"expired":        b.f.token(t, subject, "", map[string]any{"aud": fixtureAgentAudience, "exp": time.Now().Add(-time.Minute).Unix()}),
		"wrong audience": b.f.token(t, subject, "", map[string]any{"aud": "portal", "exp": time.Now().Add(4 * time.Minute).Unix()}),
	}
	_, _, before := b.agentViewCounts()
	for name, raw := range unverifiable {
		for _, client := range []*http.Client{agentClient(b), b.client} {
			status, body, _ := agentRequest(t, b, client, http.MethodGet, "/portal/operator?lang=en", raw)
			if status != http.StatusUnauthorized || strings.Contains(body, "<html") {
				t.Errorf("%s bearer answered %d", name, status)
			}
		}
	}
	if _, _, after := b.agentViewCounts(); after != before {
		t.Fatal("an unverifiable bearer was recorded as an agent")
	}

	// A verified machine without the view grant is refused and recorded.
	if status, _, _ := agentRequest(t, b, agentClient(b), http.MethodGet, "/portal/operator?lang=en", fixtureAgentToken(t, b, agentViewNoGrants)); status != http.StatusForbidden {
		t.Fatalf("a machine without the view grant loaded a page: %d", status)
	}
	if rows := b.auditRows(); rows[len(rows)-1] != "agent portal.view refused" {
		t.Fatalf("a missing view grant was not recorded: %q", rows[len(rows)-1])
	}
}

// The company area reads only through a current company membership: before an
// operator opens it, or after the operator loses access, it is unavailable.
func TestMachineViewNeedsACurrentCompanyMembership(t *testing.T) {
	b := newCompanyOperatorFixture(t)
	grantCompanyWorkspaceFixture(t)
	token := fixtureAgentToken(t, b, linkFixtureAgent(t, b, []string{agentPortalView}))
	view := func(path string) int {
		status, _, _ := agentRequest(t, b, agentClient(b), http.MethodGet, path+"?lang=en", token)
		return status
	}
	if status := view("/portal/"); status != http.StatusServiceUnavailable {
		t.Fatalf("the company area opened before the operator opened the company workspace: %d", status)
	}
	const overview = "/portal/operator?lang=en"
	if status, _, _ := b.request(http.MethodPost, "/portal/company/enter?lang=en", url.Values{"csrf_token": {b.csrf(overview)}}, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the operator could not open the company workspace: %d", status)
	}
	if status := view("/portal/"); status != http.StatusOK {
		t.Fatalf("the company area was unavailable with a current company membership: %d", status)
	}
	migrator := migrationDB(t)
	fixtureExec(t, migrator, "UPDATE portal_memberships SET revoked=true WHERE client_id=$1 AND role='client'", operatorWorkspace)
	if status := view("/portal/"); status != http.StatusServiceUnavailable {
		t.Fatalf("the company area stayed open after its membership ended: %d", status)
	}
	if status := view("/portal/operator"); status != http.StatusOK {
		t.Fatalf("the operator area was unavailable: %d", status)
	}
	fixtureExec(t, migrator, "UPDATE portal_memberships SET revoked=true WHERE client_id=$1 AND role='operator'", operatorWorkspace)
	if status := view("/portal/operator"); status != http.StatusServiceUnavailable {
		t.Fatalf("the operator area stayed open without a current operator membership: %d", status)
	}
	want := []string{"failed", "allowed", "failed", "allowed", "failed"}
	var got []string
	for _, row := range b.auditRows() {
		if outcome, ok := strings.CutPrefix(row, "agent portal.view "); ok {
			got = append(got, outcome)
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("agent views were recorded as %q", got)
	}
}

// agentClient is the fixture's TLS client without the operator's cookie jar.
func agentClient(b *browserFixture) *http.Client {
	client := *b.site.Client()
	client.Jar = nil
	return &client
}

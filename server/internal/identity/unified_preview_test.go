package identity

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/webapp"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
)

func TestOperatorCanStartAnInvitationWithoutClientPreview(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	b.invite("pending-customer", "fixture-customer", "client")
	b.atRoot()
	checkOperatorWorkspaceActions(t, b)
}

func checkOperatorWorkspaceActions(t *testing.T, b *browserFixture) {
	t.Helper()
	for _, lang := range []string{"en", "da"} {
		invitePath := "/operator/invitations/new?lang=" + lang
		previewForm := `method="post" action="/preview?lang=` + lang + `"`
		for _, path := range []string{"/operator", "/operator/customers"} {
			status, page, _ := b.request(http.MethodGet, path+"?lang="+lang, nil, "")
			if status != http.StatusOK || !strings.Contains(page, `href="/operator/customers?lang=`+lang+`"`) ||
				strings.Contains(page, invitePath) || strings.Contains(page, previewForm) {
				t.Fatalf("%s (%s): workspace navigation or preview does not match, status=%d", path, lang, status)
			}
		}
		status, page, _ := b.request(http.MethodGet, invitePath, nil, "")
		if status != http.StatusOK || !strings.Contains(page, `action="/operator/api/invitations?lang=`+lang+`&amp;focus=workspace"`) && !strings.Contains(page, `href="/operator/customers?lang=`+lang+`"`) {
			t.Fatalf("operator could not reach the invitation form (%s), status=%d", lang, status)
		}
	}
}

func TestOperatorCustomerViewKeepsOrdersAndIdentityInSeparateStores(t *testing.T) {
	b := newBrowserFixture(t)
	demo, previewMigrator := unifiedPreviewFixture(t, b.pool)
	rewindHostingPeriodsFixture(t, previewMigrator)
	ctx := t.Context()
	if err := b.svc.LinkOperators([]string{sharedOperator}); err != nil {
		t.Fatal(err)
	}
	confirmationFixture(t, b)
	if err := b.svc.LinkOrderTerms(checkoutFixtureTerms(fixtureTermsEN, fixtureTermsDA, true)); err != nil {
		t.Fatal(err)
	}
	enableRequiredDeliveryWindows(t, b)
	release, err := webapp.ParseReleaseVersion("3.52.0")
	if err != nil {
		t.Fatal(err)
	}
	b.svc.LinkReleaseVersion(release)
	checkStore := func(ctx context.Context) error { return CheckSchemaCurrent(ctx, demo) }
	if err := b.svc.LinkClientPreview(b.pool, checkStore); err == nil {
		t.Fatal("preview accepted the production session store")
	}
	if err := b.svc.LinkClientPreview(demo, checkStore); err != nil {
		t.Fatal(err)
	}
	b.atRoot()
	signIn := func(subject string) {
		t.Helper()
		b.as(subject)
		callback := b.startAt("/sign-in?lang=en")
		if status, _, header := b.request(http.MethodGet, callback, nil, ""); status != http.StatusSeeOther || header.Get("Location") != "/?lang=en" {
			t.Fatalf("shared sign-in failed: %d", status)
		}
	}

	b.invite(customerSubject, "fixture-customer", "client")
	signIn(customerSubject)
	if status, page, _ := b.request(http.MethodPost, "/preview", url.Values{"csrf_token": {b.csrf("/")}}, b.site.URL); status != http.StatusForbidden || !strings.Contains(page, "The form could not be processed") {
		t.Fatalf("ordinary customer could enter preview, or was told about it: %d", status)
	}
	b.client.Jar, err = cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	signIn(sharedOperator)
	checkOperatorWorkspaceActions(t, b)
	start := url.Values{"csrf_token": {b.csrf("/operator")}, "lang": {"en"}}
	if status, _, _ := b.request(http.MethodPost, "/preview", start, b.site.URL); status != http.StatusServiceUnavailable {
		t.Fatalf("preview accepted a session before the practice schema was current: %d", status)
	}
	if err := MigrateWithRuntimeRole(ctx, previewMigrator, "portal_preview_web"); err != nil {
		t.Fatal(err)
	}
	if status, _, header := b.request(http.MethodPost, "/preview", start, b.site.URL); status != http.StatusSeeOther || header.Get("Location") != "/?lang=en" {
		t.Fatalf("the existing operator session failed to switch on the same host: %d", status)
	}
	if status, _, _ := b.request(http.MethodGet, "/operator", nil, ""); status != http.StatusForbidden {
		t.Fatalf("preview kept access to actual operator routes: %d", status)
	}
	var id string
	if err := demo.QueryRow(ctx, `SELECT id FROM portal_requests WHERE client_id=$1 AND product='website'`, previewWorkspace).Scan(&id); err != nil {
		t.Fatalf("fixture did not seed a fictional website quote: %v", err)
	}
	path := "/requests/" + id
	for _, lang := range []string{"en", "da"} {
		status, body, _ := b.request(http.MethodGet, path+"?lang="+lang, nil, "")
		if status != http.StatusOK || !strings.Contains(body, `id="before-order"`) {
			t.Fatalf("%s preview omitted the order steps before proposal acceptance", lang)
		}
		const releaseLink = `<a class="release-version" href="https://github.com/devantler-tech/business-site/releases/tag/v3.52.0" rel="noreferrer">v3.52.0</a>`
		if !strings.Contains(body, releaseLink) {
			t.Fatalf("%s preview omitted the deployed version link", lang)
		}
	}
	checkCheckoutServiceArea(t, b, path, path+`/proposal-review"`)
	review := checkCheckoutReviewServiceArea(t, b, path, true)
	quote, _ := generatedProposal("website", "Demo website", "en", true)
	if price := fmt.Sprintf("<dd>%d DKK</dd>", quote.OneTimeDKK()); !strings.Contains(review, price) ||
		!strings.Contains(review, quote.MonthlyTerms) || !strings.Contains(review, "21 calendar days") {
		t.Fatal("fictional proposal does not show the admitted hosting offer, price and delivery window")
	}
	confirm := workNativeForm(t, review, "proposal-acceptance")
	if status, _, _ := b.request(http.MethodPost, path+"/proposal-acceptance", confirm, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("fictional proposal did not confirm: %d", status)
	}
	contact := workNativeForm(t, mustPage(t, b, "/contact"), "contact")
	contact.Set("name", "Fictional Client")
	contact.Set("email", "client@example.invalid")
	if status, _, _ := b.request(http.MethodPost, "/contact", contact, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("fictional contact was not saved: %d", status)
	}
	danishOrder := mustPage(t, b, path+"?lang=da")
	if !strings.Contains(danishOrder, "et eksempel på hosting i portalen") {
		t.Fatal("Danish practice checkout omitted the project processing schedule")
	}
	purchase := workNativeForm(t, mustPage(t, b, path+"?lang=en"), "orders")
	checkCustomerViewRelease(t, b, demo, path+"/orders", purchase)
	checkCheckoutServiceArea(t, b, path, `id="order-boundary"`)
	if first, second := concurrentPortalPosts(b, path+"/orders", purchase, purchase); first != http.StatusSeeOther || second != http.StatusSeeOther {
		t.Fatalf("fictional order and retry returned %d and %d", first, second)
	}
	var orders, outside, copiedAuthority, quoteAuthors int
	if err := demo.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM portal_orders),
 (SELECT count(*) FROM portal_invoices) + (SELECT count(*) FROM portal_order_charges) + (SELECT count(*) FROM portal_mail_deliveries) +
 (SELECT count(*) FROM portal_card_checkouts) + (SELECT count(*) FROM portal_work_approvals),
 (SELECT count(*) FROM portal_sessions) + (SELECT count(*) FROM portal_memberships WHERE role='operator'
   AND (issuer,subject,client_id) IS DISTINCT FROM ($1,$2,$3)),
 (SELECT count(*) FROM portal_memberships WHERE role='operator' AND NOT revoked AND (issuer,subject,client_id)=($1,$2,$3))`,
		previewQuoteIssuer, previewQuoteSubject, previewQuoteWorkspace).Scan(&orders, &outside, &copiedAuthority, &quoteAuthors); err != nil || orders != 1 || outside != 0 || copiedAuthority != 0 || quoteAuthors != 1 {
		t.Fatalf("fictional store has %d orders, %d rows of work outside and %d copied authority rows: %v", orders, outside, copiedAuthority, err)
	}
	// Mail for the order stays in the fictional outbox: the view can't send any.
	if status, agreement, _ := b.request(http.MethodGet, path+"/agreement", nil, ""); status != http.StatusOK ||
		!strings.Contains(agreement, fixtureTermsEN) || !strings.Contains(agreement, fixtureTermsDA) ||
		!strings.Contains(agreement, "fictional data to demonstrate hosting in the portal") {
		t.Fatalf("the practice order did not retain its terms and project processing schedule: %d", status)
	}
	if err := b.svc.clientPreview.SendQueuedMail(ctx); err == nil {
		t.Fatal("the customer view sent mail")
	}
	// Repeated setup must preserve the purchased example and its original quote.
	if err := pgx.BeginFunc(ctx, demo, func(tx pgx.Tx) error { return seedPreviewFixtures(ctx, tx, previewWorkspace, true, true) }); err != nil {
		t.Fatal(err)
	}
	var quotes int
	if err := demo.QueryRow(ctx, `SELECT count(*) FROM portal_requests WHERE product='website' AND client_id=$1`, previewWorkspace).Scan(&quotes); err != nil || quotes != 1 {
		t.Fatalf("setup retained %d website examples, want the purchased one: %v", quotes, err)
	}
	if _, err := demo.Exec(ctx, `INSERT INTO portal_request_closures(request_id,client_id,client_issuer,client_subject,agreed_notice)
 SELECT id,client_id,$2,$3,'Cancel the example request.' FROM portal_requests WHERE client_id=$1 AND title='Demo app'`,
		previewWorkspace, b.f.issuer, previewSubject); err != nil {
		t.Fatal(err)
	}
	checkPreviewPaceRequest(t, b, demo, id)
	var previewRows int
	if err := b.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM portal_requests WHERE client_id=$1) +
 (SELECT count(*) FROM portal_memberships WHERE client_id=$1 OR issuer=$2) +
 (SELECT count(*) FROM portal_orders) + (SELECT count(*) FROM portal_mail_outbox)`, previewWorkspace, previewQuoteIssuer).Scan(&previewRows); err != nil || previewRows != 0 {
		t.Fatalf("ordinary store acquired fictional customer rows: %d, %v", previewRows, err)
	}
	degraded := New(b.pool, b.svc.broker, b.svc.flags)
	if err := degraded.LinkOperators([]string{sharedOperator}); err != nil {
		t.Fatal(err)
	}
	if err := degraded.LinkPublicSite(fixtureSite); err != nil {
		t.Fatal(err)
	}
	degraded.EnableClientPreviewSessions()
	degradedHandler := portalHandler(t, degraded, b.callbackURL())
	b.mu.Lock()
	healthy := b.handler
	b.handler = degradedHandler
	b.mu.Unlock()
	status, page, _ := b.request(http.MethodGet, path+"?lang=en", nil, "")
	backCSRF := csrfInput.FindStringSubmatch(page)
	if status != http.StatusServiceUnavailable || len(backCSRF) != 2 || !strings.Contains(page, "Return to operator workspace") {
		t.Fatalf("preview storage outage hid the return to operator action: %d", status)
	}
	back := url.Values{"csrf_token": {html.UnescapeString(backCSRF[1])}, "lang": {"en"}}
	if status, _, header := b.request(http.MethodPost, "/preview/leave", back, b.site.URL); status != http.StatusSeeOther || header.Get("Location") != "/operator?lang=en" {
		t.Fatalf("return did not restore the operator view on the same host: %d", status)
	}
	if status, page, _ := b.request(http.MethodGet, "/operator?lang=en", nil, ""); status != http.StatusOK || strings.Contains(page, "Open client preview") {
		t.Fatalf("ordinary operator unavailable or offered an unavailable preview: %d", status)
	}
	b.mu.Lock()
	b.handler = healthy
	b.mu.Unlock()
	start.Set("csrf_token", b.csrf("/operator"))
	if status, _, _ := b.request(http.MethodPost, "/preview", start, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("could not re-enter fictional workspace: %d", status)
	}
	var appTotal, appOpen int
	if err := demo.QueryRow(ctx, `SELECT count(*), count(*) FILTER(WHERE c.request_id IS NULL)
 FROM portal_requests q LEFT JOIN portal_request_closures c ON (c.request_id,c.client_id)=(q.id,q.client_id)
 WHERE q.client_id=$1 AND q.title='Demo app'`, previewWorkspace).Scan(&appTotal, &appOpen); err != nil || appTotal != 1 || appOpen != 0 {
		t.Fatalf("re-entered preview has %d app examples and %d open: %v", appTotal, appOpen, err)
	}
	demo.Close()
	status, page, _ = b.request(http.MethodGet, path+"?lang=en", nil, "")
	if status < http.StatusBadRequest || !strings.Contains(page, "Return to operator workspace") || !csrfInput.MatchString(page) {
		t.Errorf("a preview database lost after startup hid the return form: %d", status)
	}
	revokeFixtureAccess(ctx, t, b, sharedOperator)
	if status, _, _ := b.request(http.MethodGet, path, nil, ""); status != http.StatusForbidden {
		t.Fatalf("a revoked operator reached fictional storage: %d", status)
	}
}

// mustPage is a page that the current session can open.
func mustPage(t *testing.T, b *browserFixture, path string) string {
	t.Helper()
	status, page, _ := b.request(http.MethodGet, path, nil, "")
	if status != http.StatusOK {
		t.Fatalf("%s: %d", path, status)
	}
	return page
}

// checkCustomerViewRelease closes the portal's identity gate while an order in the view
// waits for its last switch. The view has no switches of its own, so it ends there.
func checkCustomerViewRelease(t *testing.T, b *browserFixture, demo *pgxpool.Pool, path string, purchase url.Values) {
	t.Helper()
	names := append(acceptanceFlagNames(), "portal-invoice-billing")
	flags := map[string]memprovider.InMemoryFlag{}
	for _, key := range names {
		flags[key] = memprovider.InMemoryFlag{Key: key, State: memprovider.Enabled, DefaultVariant: "on", Variants: map[string]any{"on": true}}
	}
	provider := &finalRequestProvider{
		FeatureProvider: memprovider.NewInMemoryProvider(flags), key: "portal-invoice-billing",
		blockAt: 3, blocked: make(chan struct{}), release: make(chan struct{}),
	}
	if err := b.flags.SetProviderAndWait(t.Context(), provider); err != nil {
		t.Fatal(err)
	}
	release := onceRelease(provider.release)
	defer release()
	result := make(chan int, 1)
	go func() {
		status, _, _ := b.request(http.MethodPost, path, purchase, b.site.URL)
		result <- status
	}()
	select {
	case <-provider.blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("the order did not reach its last switch")
	}
	// Only the identity gate closes, so nothing else can refuse the order.
	setFixturePortalFlags(t, b, names, []any{false, true, true, true, true, true, true})
	release()
	select {
	case status := <-result:
		if status != http.StatusForbidden {
			t.Errorf("an order survived closure of the portal's identity gate: %d", status)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the order did not finish after its last switch was released")
	}
	var orders int
	if err := demo.QueryRow(t.Context(), "SELECT count(*) FROM portal_orders").Scan(&orders); err != nil || orders != 0 {
		t.Errorf("the closed identity gate retained %d orders: %v", orders, err)
	}
	setFixturePortalFlags(t, b, names, []any{true, true, true, true, true, true, true})
}

// The shared and product test runners already provide an exclusively owned
// disposable service. Create a second database only on that fixed fixture.
func unifiedPreviewFixture(t *testing.T, primary *pgxpool.Pool) (*pgxpool.Pool, *pgxpool.Pool) {
	t.Helper()
	cfg := primary.Config().ConnConfig
	if (cfg.Host != "127.0.0.1" && cfg.Host != "localhost") || (cfg.Port != 5432 && cfg.Port != 55444) ||
		cfg.Database != "portal_identity_test" || cfg.User != "portal_runtime" || cfg.Password != "fixture-only" {
		t.Fatal("refusing to create a second database outside the owned synthetic fixture")
	}
	adminConfig := primary.Config()
	adminConfig.ConnConfig.Database = "postgres"
	adminConfig.ConnConfig.User = "portal_fixture_owner"
	admin, err := pgxpool.NewWithConfig(t.Context(), adminConfig)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	for _, resource := range []struct{ create, drop string }{
		{
			create: "CREATE ROLE portal_preview_web LOGIN PASSWORD 'fixture-only' NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOBYPASSRLS",
			drop:   "DROP ROLE portal_preview_web",
		}, {
			create: "CREATE DATABASE portal_preview OWNER portal_migrator",
			drop:   "DROP DATABASE portal_preview",
		},
	} {
		if _, err := admin.Exec(t.Context(), resource.create); err != nil {
			t.Fatalf("create the fictional storage fixture: %v", err)
		}
		t.Cleanup(func() {
			cleanup, finish := context.WithTimeout(context.Background(), 5*time.Second)
			defer finish()
			if _, err := admin.Exec(cleanup, resource.drop); err != nil {
				t.Errorf("remove a fictional storage fixture: %v", err)
			}
		})
	}
	migrationConfig := primary.Config()
	migrationConfig.ConnConfig.Database = "portal_preview"
	migrationConfig.ConnConfig.User = "portal_migrator"
	migrator, err := pgxpool.NewWithConfig(t.Context(), migrationConfig)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(migrator.Close)
	if err := MigrateWithRuntimeRole(t.Context(), migrator, "portal_preview_web"); err != nil {
		t.Fatal(err)
	}
	demoConfig := primary.Config()
	demoConfig.ConnConfig.Database = "portal_preview"
	demoConfig.ConnConfig.User = "portal_preview_web"
	demo, err := pgxpool.NewWithConfig(t.Context(), demoConfig)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(demo.Close)
	if err := CheckPreviewReceiptRole(t.Context(), demo, true); err != nil {
		t.Fatal(err)
	}
	return demo, migrator
}

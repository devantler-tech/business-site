package identity

import (
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/alexedwards/scs/v2"
	"github.com/jackc/pgx/v5/pgconn"
)

func newCompanyOperatorFixture(t *testing.T) *browserFixture {
	t.Helper()
	b := newBrowserFixture(t)
	if err := b.svc.LinkOperators([]string{sharedOperator}); err != nil {
		t.Fatal(err)
	}
	internalOrderFlags(t, b, true)
	b.as(sharedOperator)
	b.finish(b.start())
	return b
}

func TestOperatorCanSubmitCompanyWorkWithTheSameSignIn(t *testing.T) {
	b := newCompanyOperatorFixture(t)
	const operatorPage = "/portal/operator?lang=en"
	const enter = "/portal/company/enter?lang=en"
	const leave = "/portal/company/leave?lang=en"
	page := mustPage(t, b, operatorPage)
	if strings.Contains(page, "/portal/company/enter") {
		t.Fatal("company workspace entry was visible before the internal grant")
	}
	if err := GrantCompanyWorkspace(t.Context(), migrationDB(t)); err != nil {
		t.Fatal(err)
	}
	operatorCookie := b.cookie()
	entryPage := mustPage(t, b, operatorPage)
	if !strings.Contains(entryPage, "Open company workspace") {
		t.Fatal("the approved company workspace was unavailable to the operator")
	}
	status, _, _ := b.request(http.MethodPost, enter, url.Values{
		"csrf_token": {b.csrf(operatorPage)}, "workspace": {"another-workspace"},
	}, b.site.URL)
	if status != http.StatusBadRequest {
		t.Fatalf("entry accepted a caller-selected workspace: %d", status)
	}
	status, _, _ = b.request(http.MethodPost, enter, url.Values{"csrf_token": {b.csrf(operatorPage)}}, b.site.URL)
	if status != http.StatusSeeOther || b.cookie().Value == operatorCookie.Value {
		t.Fatalf("company mode did not rotate the operator session: %d", status)
	}
	if status, _, _ := b.request(http.MethodGet, operatorPage, nil, ""); status != http.StatusForbidden {
		t.Fatalf("company client could enter the operator portal: %d", status)
	}
	home := mustPage(t, b, "/portal/?lang=en")
	if !strings.Contains(home, "Internal orders cost DKK 0.") || strings.Contains(home, "Ordering and payments are not available yet.") {
		t.Fatal("the company home did not show the internal ordering terms clearly")
	}
	if strings.Contains(home, `href="/portal/workspaces?lang=en"`) || !strings.Contains(home, `action="/portal/company/leave?lang=en"`) {
		t.Fatal("company mode exposed the customer workspace switcher or lost its operator return")
	}
	const title = "Fictional company workspace request"
	form := workNativeForm(t, mustPage(t, b, "/portal/requests/new?lang=en"), "requests")
	status, _, headers := b.request(http.MethodPost, "/portal/requests", url.Values{
		"csrf_token": {form.Get("csrf_token")}, "submission_key": {form.Get("submission_key")},
		"lang": {"en"}, "product": {"website"}, "title": {title},
		"brief": {"Build a fictional company project for the workspace acceptance fixture."},
	}, b.site.URL)
	if status != http.StatusSeeOther || !strings.HasPrefix(headers.Get("Location"), "/portal/requests/") {
		t.Fatalf("company request did not reach its receipt: %d", status)
	}
	receipt := headers.Get("Location")
	var workspace string
	if err := b.pool.QueryRow(t.Context(), "SELECT client_id FROM portal_requests WHERE title=$1", title).Scan(&workspace); err != nil || workspace != operatorWorkspace {
		t.Fatalf("company request was not persisted in its real workspace: %s, %v", workspace, err)
	}

	company := b.client
	triageSignIn(t, b, customerSubject, "other-workspace", "client")
	if status, _, _ := b.request(http.MethodGet, receipt, nil, ""); status != http.StatusNotFound {
		t.Fatalf("another workspace could access the company request: %d", status)
	}
	status, _, _ = b.request(http.MethodPost, enter, url.Values{"csrf_token": {b.csrf("/portal/?lang=en")}}, b.site.URL)
	if status != http.StatusForbidden {
		t.Fatalf("a client could enter the company workspace: %d", status)
	}
	b.client = company
	companyCookie := b.cookie()
	status, _, _ = b.request(http.MethodPost, leave, url.Values{"csrf_token": {b.csrf(receipt)}}, b.site.URL)
	if status != http.StatusSeeOther || b.cookie().Value == companyCookie.Value {
		t.Fatalf("leaving company mode did not restore operator access: %d", status)
	}
	const unrelated = "Fictional customer workspace request"
	seedTriageRequest(t, b, strings.Repeat("W", 26), unrelated, time.Now())
	for _, lang := range []string{"en", "da"} {
		inbox := "/portal/operator/requests?lang=" + lang
		list := mustPage(t, b, inbox)
		_, afterTitle, found := strings.Cut(list, ">"+title+"</a>")
		row, _, closed := strings.Cut(afterTitle, "</li>")
		if !found || !closed || !strings.Contains(row, operatorWorkspace) || !strings.Contains(list, unrelated) {
			t.Errorf("%s inbox did not name the company workspace on its request", lang)
		}
		results := mustPage(t, b, inbox+"&q="+strings.ToUpper(operatorWorkspace))
		if !strings.Contains(results, ">"+title+"</a>") || strings.Contains(results, unrelated) {
			t.Errorf("%s workspace search did not isolate the company request", lang)
		}
		audit := mustPage(t, b, "/portal/operator/audit?lang="+lang+"&q="+operatorWorkspace)
		label := `class="operator-audit-target">· <strong>` + operatorWorkspace + "</strong>"
		if got := strings.Count(audit, label); got != 2 {
			t.Errorf("%s audit showed the company workspace on %d of 2 matching transitions", lang, got)
		}
	}
	completeCompanyOrder(t, b, strings.Split(receipt, "?")[0])
	var transitions int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_operator_audit
 WHERE actor_subject=$1 AND target=$2 AND action IN ('company.enter','company.leave') AND outcome='allowed'`,
		sharedOperator, operatorWorkspace).Scan(&transitions); err != nil || transitions != 3 {
		t.Fatalf("company session transitions lost their operator audit evidence: %d, %v", transitions, err)
	}
}

func TestCompanyRoleSwitchRefusesAnOldOperatorSession(t *testing.T) {
	b := newCompanyOperatorFixture(t)
	grantCompanyWorkspaceFixture(t)
	original := b.cookie()
	const operatorPage = "/portal/operator?lang=en"
	const enter = "/portal/company/enter?lang=en"
	status, _, _ := b.request(http.MethodPost, enter, url.Values{"csrf_token": {b.csrf(operatorPage)}}, b.site.URL)
	if status != http.StatusSeeOther {
		t.Fatalf("company entry returned %d", status)
	}
	assertCompanySessionNeedsSignInAfterRollback(t, b)
	companyJar := b.client.Jar
	b.client.Jar, _ = cookiejar.New(nil)
	origin, _ := url.Parse(b.site.URL)
	b.client.Jar.SetCookies(origin, []*http.Cookie{original})
	if status, _, _ := b.request(http.MethodGet, operatorPage, nil, ""); status != http.StatusForbidden {
		t.Fatalf("the old operator session remained usable: %d", status)
	}
	b.client.Jar = companyJar
	leaveToken := b.csrf("/portal/?lang=en")
	fixtureExec(t, migrationDB(t), "DELETE FROM portal_internal_funding_workspaces WHERE workspace_id=$1", operatorWorkspace)
	if status, body, _ := b.request(http.MethodGet, "/portal/requests?lang=en", nil, ""); status != http.StatusOK ||
		!strings.Contains(body, "You can still submit requests while ordering is paused.") {
		t.Fatalf("removing funding affected company access or left ordering enabled: %d", status)
	}
	status, _, _ = b.request(http.MethodPost, "/portal/company/leave?lang=en", url.Values{"csrf_token": {leaveToken}}, b.site.URL)
	if status != http.StatusSeeOther {
		t.Fatalf("the company session could not return after funding was removed: %d", status)
	}
}

func TestCompanyWorkspaceStaysOpenWhileOrderingIsOff(t *testing.T) {
	b := newCompanyOperatorFixture(t)
	grantCompanyWorkspaceFixture(t)
	flags := append(acceptanceFlagNames(), "portal-internal-ordering")
	setFixturePortalFlags(t, b, flags, []any{true, true, true, true, true, true, false})

	const overview = "/portal/operator?lang=en"
	if !strings.Contains(mustPage(t, b, overview), "Open company workspace") {
		t.Fatal("pausing company ordering hid the company workspace")
	}
	if status, _, _ := b.request(http.MethodPost, "/portal/company/enter?lang=en", url.Values{"csrf_token": {b.csrf(overview)}}, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the operator could not enter while ordering was off: %d", status)
	}
	page := mustPage(t, b, "/portal/?lang=en")
	if !strings.Contains(page, "devantler-tech") || !strings.Contains(page, "You can still submit requests while ordering is paused.") {
		t.Fatal("the company view did not reflect the paused checkout")
	}
	if status, _, _ := b.request(http.MethodGet, "/portal/requests/new?lang=en", nil, ""); status != http.StatusOK {
		t.Fatalf("the company could not open a project request while ordering was off: %d", status)
	}
}

func TestCompanyWorkspaceStaysOpenWithoutFundingGrant(t *testing.T) {
	b := newCompanyOperatorFixture(t)
	fixtureExec(t, migrationDB(t), "INSERT INTO portal_workspaces(id) VALUES ('devantler-tech')")
	flags := append(acceptanceFlagNames(), "portal-internal-ordering", "portal-invoice-billing")
	setFixturePortalFlags(t, b, flags, []any{true, true, true, true, true, true, true, true})

	const overview = "/portal/operator?lang=en"
	if !strings.Contains(mustPage(t, b, overview), "Open company workspace") {
		t.Fatal("billing configuration hid the company workspace")
	}
	if status, _, _ := b.request(http.MethodPost, "/portal/company/enter?lang=en", url.Values{"csrf_token": {b.csrf(overview)}}, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the operator could not enter an unfunded company workspace: %d", status)
	}
	page := mustPage(t, b, "/portal/?lang=en")
	if !strings.Contains(page, "You can still submit requests while ordering is paused.") {
		t.Fatal("the company view offered ordering without funding")
	}
	if status, _, _ := b.request(http.MethodGet, "/portal/requests/new?lang=en", nil, ""); status != http.StatusOK {
		t.Fatalf("project intake depended on the company funding grant: %d", status)
	}
}

func assertCompanySessionNeedsSignInAfterRollback(t *testing.T, b *browserFixture) {
	t.Helper()
	key := base64.RawURLEncoding.EncodeToString(digest(b.cookie().Value))
	var data []byte
	if err := b.pool.QueryRow(t.Context(), "SELECT data FROM portal_sessions WHERE token=$1", key).Scan(&data); err != nil {
		t.Fatal(err)
	}
	_, values, err := (scs.GobCodec{}).Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	incarnation, ok := values["membership_incarnation"].(string)
	if !ok || incarnation == "" || values["subject"] != sharedOperator || values[companySessionKey] == incarnation {
		t.Fatal("company SCS session did not retain separate operator and client incarnations")
	}
	ordinary := Principal{issuer: b.f.issuer, subject: sharedOperator, audience: b.svc.broker.clientID,
		membershipIncarnation: incarnation, expires: time.Now().Add(time.Minute)}
	if _, _, err := b.svc.membership(t.Context(), ordinary); !errors.Is(err, ErrDenied) {
		t.Fatalf("a release unaware of company sessions could restore operator access: %v", err)
	}
}

func grantCompanyWorkspaceFixture(t *testing.T) {
	t.Helper()
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_workspaces(id) VALUES ('devantler-tech');
 INSERT INTO portal_internal_funding_workspaces(workspace_id) VALUES ('devantler-tech');`)
}

func completeCompanyOrder(t *testing.T, b *browserFixture, receipt string) {
	t.Helper()
	checkout, action := openCompanyOfferCheckout(t, b, receipt, "2995", "0")
	if !strings.Contains(checkout, "0 DKK to pay") || !strings.Contains(checkout, "2,995 DKK") {
		t.Fatal("company checkout did not show the list price and zero payable amount")
	}
	order := workNativeForm(t, checkout, "orders")
	fixtureExec(t, migrationDB(t), "DELETE FROM portal_internal_funding_workspaces WHERE workspace_id=$1", operatorWorkspace)
	paused := mustPage(t, b, receipt+"?lang=en")
	if strings.Contains(paused, "Place internal order") || !strings.Contains(paused, "You can still submit requests while ordering is paused.") {
		t.Fatal("company checkout stayed available after funding was removed")
	}
	order.Set("collection", "invoice")
	if status, _, _ := b.request(http.MethodPost, receipt+"/orders", order, b.site.URL); status != http.StatusForbidden {
		t.Fatalf("company checkout used invoice billing when its own funding was removed: %d", status)
	}
	order.Set("collection", "internal")
	if status, _, _ := b.request(http.MethodPost, receipt+"/orders", order, b.site.URL); status != http.StatusForbidden {
		t.Fatalf("a stale checkout placed a company order without funding: %d", status)
	}
	if err := GrantCompanyWorkspace(t.Context(), migrationDB(t)); err != nil {
		t.Fatal(err)
	}
	action(receipt+"/orders", order)
	var internalOrders, billingEffects int
	if err := b.pool.QueryRow(t.Context(), `SELECT
    (SELECT count(*) FROM portal_orders WHERE client_id='devantler-tech' AND collection='internal'),
    (SELECT count(*) FROM portal_order_charges) + (SELECT count(*) FROM portal_card_checkouts) +
    (SELECT count(*) FROM portal_invoices) + (SELECT count(*) FROM portal_launch_places)`).Scan(&internalOrders, &billingEffects); err != nil || internalOrders != 1 || billingEffects != 0 {
		t.Fatalf("company order or payment side effects were wrong: orders=%d billing=%d err=%v", internalOrders, billingEffects, err)
	}
}

func openCompanyOfferCheckout(t *testing.T, b *browserFixture, receipt, oneTime, monthly string) (string, func(string, url.Values)) {
	t.Helper()
	detail := strings.Replace(receipt, "/portal/requests/", "/portal/operator/requests/", 1)
	offer := workNativeForm(t, mustPage(t, b, detail+"?lang=en"), "proposals")
	for key, value := range map[string]string{
		"scope": "A contact form", "deliverables": "A fictional site",
		"currency": "DKK", "one_time_dkk": oneTime, "one_time_terms": "One iteration",
		"monthly_dkk": monthly,
	} {
		offer.Set(key, value)
	}
	if monthly != "0" {
		offer.Set("monthly_terms", "Hosting and routine maintenance")
	}
	action := func(path string, form url.Values) {
		t.Helper()
		if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("POST %s returned %d", path, status)
		}
	}
	action(detail+"/proposals", offer)
	action(detail+"/proposal-visibility", workNativeForm(t, mustPage(t, b, detail+"?lang=en"), "proposal-visibility"))
	action("/portal/company/enter?lang=en", url.Values{"csrf_token": {b.csrf("/portal/operator?lang=en")}})

	review := workNativeForm(t, mustPage(t, b, receipt+"?lang=en"), "proposal-review")
	status, decision, _ := b.request(http.MethodPost, receipt+"/proposal-review", review, b.site.URL)
	if status != http.StatusOK {
		t.Fatalf("company offer review returned %d", status)
	}
	action(receipt+"/proposal-acceptance", workNativeForm(t, decision, "proposal-acceptance"))
	confirmationFixture(t, b)
	action("/portal/contact", contactForm(b.csrf("/portal/contact?lang=en"), "0", "Fictional Operator", "staff@example.invalid", "Company"))
	return mustPage(t, b, receipt+"?lang=en"), action
}

func TestCompanyGrantStaysLockedDuringAuthorizedRequests(t *testing.T) {
	b := newBrowserFixture(t)
	grantCompanyWorkspaceFixture(t)
	tx, err := b.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer rollbackProposalWrite(t.Context(), tx)
	if err := lockInternalWorkspace(t.Context(), tx); err != nil {
		t.Fatal(err)
	}
	var workspace string
	err = migrationDB(t).QueryRow(t.Context(), `SELECT workspace_id FROM portal_internal_funding_workspaces WHERE workspace_id=$1 FOR UPDATE NOWAIT`, operatorWorkspace).Scan(&workspace)
	var locked *pgconn.PgError
	if !errors.As(err, &locked) || locked.Code != "55P03" {
		t.Fatalf("the funding authority could change during a company request: %v", err)
	}
}

func TestCompanySessionRequiresCurrentOperatorMembership(t *testing.T) {
	b := newCompanyOperatorFixture(t)
	grantCompanyWorkspaceFixture(t)
	status, _, _ := b.request(http.MethodPost, "/portal/company/enter?lang=en",
		url.Values{"csrf_token": {b.csrf("/portal/operator?lang=en")}}, b.site.URL)
	if status != http.StatusSeeOther {
		t.Fatalf("company entry returned %d", status)
	}
	const requests = "/portal/requests?lang=en"
	b.svc.companyTransactions.Lock()
	busy, _, headers := b.request(http.MethodGet, requests, nil, "")
	b.svc.companyTransactions.Unlock()
	if busy != http.StatusServiceUnavailable || headers.Get("Retry-After") == "" {
		t.Fatalf("concurrent company access could exhaust the shared database pool: %d", busy)
	}
	if status, _, _ := b.request(http.MethodGet, requests, nil, ""); status != http.StatusOK {
		t.Fatalf("the company customer was refused before operator revocation: %d", status)
	}
	fixtureExec(t, migrationDB(t), "UPDATE portal_memberships SET revoked=true WHERE issuer=$1 AND subject=$2 AND role='operator'",
		b.f.issuer, sharedOperator)
	status, recovery, _ := b.request(http.MethodGet, requests, nil, "")
	if status != http.StatusForbidden {
		t.Fatalf("the company session survived revocation of its operator: %d", status)
	}
	signOut := workNativeForm(t, recovery, `logout\?lang=en`)
	if status, _, _ = b.request(http.MethodPost, "/portal/logout?lang=en", signOut, b.site.URL); status != http.StatusOK {
		t.Fatalf("the revoked operator could not sign out from the recovery page: %d", status)
	}
}

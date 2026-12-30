package identity

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"golang.org/x/net/html"
)

func TestCustomerCanChooseBetweenWorkspaceMemberships(t *testing.T) {
	b := newBrowserFixture(t)
	subject := customeridentity.DexSubject("multi-workspace-customer", customeridentity.ZitadelConnectorID)
	b.as(subject)
	b.finish(b.startInvited(subject, "first-workspace", "client"))
	if err := b.svc.Invite(t.Context(), Invitation{Issuer: b.f.issuer, Subject: subject, ClientID: "second-workspace", Role: "client", Expires: time.Now().Add(time.Hour)}); err != nil {
		t.Fatalf("a current member could not receive a second invitation: %v", err)
	}
	const choices = "/portal/workspaces?lang=en"
	contact := mustPage(t, b, "/portal/contact?lang=en")
	if !strings.Contains(contact, `href="`+choices+`"`) {
		t.Fatal("the customer could not switch workspaces from a task page")
	}
	status, page, _ := b.request("GET", choices, nil, "")
	if status != http.StatusOK || !strings.Contains(page, "first-workspace") || !strings.Contains(page, "second-workspace") {
		t.Fatalf("workspace choice omitted a membership or invitation: %d", status)
	}
	open := func(workspace string) int {
		form := url.Values{"workspace": {workspace}, "csrf_token": {b.csrf(choices)}}
		status, _, _ := b.request("POST", "/portal/workspaces/open?lang=en", form, b.site.URL)
		return status
	}
	if status := open("unrelated-workspace"); status != http.StatusForbidden {
		t.Fatalf("opened a workspace without a membership or invitation: %d", status)
	}
	oldToken := b.csrf(choices)
	if status := open("second-workspace"); status != http.StatusSeeOther {
		t.Fatalf("could not accept the second invitation and open its workspace: %d", status)
	}
	staleForm := url.Values{"workspace": {"first-workspace"}, "csrf_token": {oldToken}}
	if status, _, _ := b.request("POST", "/portal/workspaces/open?lang=en", staleForm, b.site.URL); status != http.StatusForbidden {
		t.Fatalf("a form rendered before switching retained write authority: %d", status)
	}
	if status, page, _ := b.request("GET", "/portal/?lang=en", nil, ""); status != http.StatusOK || !strings.Contains(page, "second-workspace") {
		t.Fatalf("the session did not enter the selected workspace: %d", status)
	}
	if got := b.memberships(subject, "client"); got != 2 {
		t.Fatalf("the second invitation replaced the original membership: %d", got)
	}
	if status := open("first-workspace"); status != http.StatusSeeOther {
		t.Fatalf("could not switch back to the first workspace: %d", status)
	}
	customerJar := b.client.Jar
	b.client.Jar, _ = cookiejar.New(nil)
	configureOperatorBrowser(t, b)
	remove := operatorMembershipForm(b, subject, "first-workspace")
	if status, _, _ := b.request("POST", operatorAPIRoot+"/members/remove", remove, b.site.URL); status != http.StatusOK {
		t.Fatalf("operator could not end one workspace membership: %d", status)
	}
	var deadline bool
	if err := b.pool.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM portal_customer_account_closures)`).Scan(&deadline); err != nil || deadline {
		t.Fatalf("removing one workspace scheduled an account that still has a membership: %v", err)
	}
	b.client.Jar = customerJar
	if status := open("first-workspace"); status != http.StatusForbidden {
		t.Fatalf("removed membership remained selectable: %d", status)
	}
	if status := open("second-workspace"); status != http.StatusSeeOther {
		t.Fatalf("membership removal blocked access to the remaining workspace: %d", status)
	}
}

func TestWorkspaceInvitationStaysPendingWhenCustomerSignsOutDuringRedemption(t *testing.T) {
	checkInterruptedWorkspaceInvitation(t, func(b *browserFixture) { b.signOut() })
}

func TestWorkspacePickerReturnsToCurrentWorkspaceWithoutSwitching(t *testing.T) {
	b := newBrowserFixture(t)
	fixtureNamedWorkspaces(t, b, "workspace-picker-customer")
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-requests", "portal-appointment-history"}, []any{true, true, true})
	cookie := b.cookie().Value
	for _, lang := range []string{"en", "da"} {
		body := mustPage(t, b, "/portal/workspaces?lang="+lang)
		checkWorkspaceMenu(t, body, lang, false)
		if strings.Count(body, "/logout?lang=") != 1 || !strings.Contains(body, `/workspaces?lang=`+lang+`" aria-current="page"`) {
			t.Error("workspace picker needs one sign out and its own current link")
		}
		doc, err := html.Parse(strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		marked, returnPath := 0, ""
		for row := range doc.Descendants() {
			if row.Data != "li" || linkAttribute(row, "aria-current") != "true" {
				continue
			}
			marked++
			if !strings.Contains(maintenanceText(row), "First Studio") || strings.Contains(maintenanceText(row), "Second Studio") {
				t.Fatal("the current marker did not identify the selected membership")
			}
			for child := range row.Descendants() {
				if child.Data == "form" {
					t.Fatal("returning to the current workspace still submits a switch")
				}
				if child.Data == "a" {
					returnPath = linkAttribute(child, "href")
				}
			}
		}
		if marked != 1 || returnPath != "/portal/?lang="+lang {
			t.Fatalf("workspace picker in %s marked %d current choices and linked to %q", lang, marked, returnPath)
		}
		if page := mustPage(t, b, returnPath); !strings.Contains(page, "First Studio") || b.cookie().Value != cookie {
			t.Fatal("returning to the selected workspace changed the workspace or session")
		}
	}
}

func TestWorkspacePickerOmitsMenuUntilAWorkspaceIsOpen(t *testing.T) {
	b := newBrowserFixture(t)
	subject := customeridentity.DexSubject("picker-invitation", customeridentity.ZitadelConnectorID)
	b.as(subject)
	b.finish(b.start())
	for _, name := range []string{"", "first-workspace"} {
		if name != "" {
			b.invite(subject, name, "client")
		}
		page := mustPage(t, b, "/portal/workspaces?lang=en")
		if strings.Contains(page, "workspace-menu") || strings.Count(page, "/logout?lang=") != 1 || !strings.Contains(page, name) {
			t.Error("show only workspace choices and sign out before opening a workspace")
		}
	}
}

func TestNewRequestShowsTheSelectedWorkspaceName(t *testing.T) {
	b := newBrowserFixture(t)
	requestFlag(t, b, true)
	fixtureNamedWorkspaces(t, b, "request-workspace-customer")
	const formPath = "/portal/requests/new"
	first := mustPage(t, b, formPath+"?lang=en")
	if !strings.Contains(first, `<p class="client-workspace">Workspace <strong>First Studio</strong></p>`) || strings.Contains(first, "Second Studio") {
		t.Fatal("the request form did not identify only the first workspace by its display name")
	}
	switchWorkspace := url.Values{"workspace": {"second-workspace"}, "csrf_token": {b.csrf("/portal/workspaces?lang=da")}}
	if status, _, _ := b.request(http.MethodPost, "/portal/workspaces/open?lang=da", switchWorkspace, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("could not open the second workspace: %d", status)
	}
	second := mustPage(t, b, formPath+"?lang=da")
	if !strings.Contains(second, `<p class="client-workspace">Arbejdsområde <strong>Second Studio</strong></p>`) || strings.Contains(second, "First Studio") {
		t.Fatal("the request form did not identify only the second workspace by its display name")
	}
}

func fixtureNamedWorkspaces(t *testing.T, b *browserFixture, username string) {
	t.Helper()
	subject := customeridentity.DexSubject(username, customeridentity.ZitadelConnectorID)
	b.as(subject)
	b.finish(b.startInvited(subject, "first-workspace", "client"))
	b.invite(subject, "second-workspace", "client")
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_workspaces(id) VALUES ('first-workspace'),('second-workspace') ON CONFLICT DO NOTHING`)
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_workspace_settings(workspace_id,display_name)
 VALUES ('first-workspace','First Studio'),('second-workspace','Second Studio')`)
}

func TestWorkspaceInvitationStaysPendingWhenPortalIsDisabledDuringRedemption(t *testing.T) {
	checkInterruptedWorkspaceInvitation(t, func(b *browserFixture) { setFlag(t, b.flags, false) })
}

func TestWorkspaceInvitationStaysPendingWhenSessionExpiresDuringFinalEvaluation(t *testing.T) {
	b := newBrowserFixture(t)
	subject := customeridentity.DexSubject("expiring-invitation-session", customeridentity.ZitadelConnectorID)
	b.as(subject)
	b.finish(b.startInvited(subject, "workspace-one", "client"))
	b.invite(subject, "workspace-two", "client")
	key := base64.RawURLEncoding.EncodeToString(digest(b.cookie().Value))
	p := Principal{issuer: b.f.issuer, subject: subject, expires: time.Now().Add(time.Minute)}
	snapshot := durableResponseSnapshot{
		key:      key,
		original: contactAuthority{principal: p, deadline: p.expires},
	}
	deadline := time.Now().Add(time.Second)
	if err := b.pool.QueryRow(t.Context(), `UPDATE portal_sessions SET expiry=$2 WHERE token=$1 RETURNING data`,
		key, deadline).Scan(&snapshot.data); err != nil {
		t.Fatal(err)
	}
	provider := installReadProvider(t, b, "portal-identity", 1)
	release := onceRelease(provider.release)
	defer release()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- b.svc.redeem(ctx, p, "workspace-two", &snapshot) }()
	select {
	case <-provider.blocked:
	case <-ctx.Done():
		t.Fatal("redemption did not reach the final evaluation")
	}
	select {
	case <-time.After(time.Until(deadline)):
	case <-ctx.Done():
		t.Fatal("the fixture session did not expire within the test")
	}
	release()
	select {
	case err := <-done:
		if !errors.Is(err, ErrDenied) {
			t.Fatalf("redemption with an expired session returned %v", err)
		}
	case <-ctx.Done():
		t.Fatal("redemption did not complete after the session expired")
	}
	assertWorkspaceInvitationPending(t, b, subject)
}

func checkInterruptedWorkspaceInvitation(t *testing.T, interrupt func(*browserFixture)) {
	t.Helper()
	b := newBrowserFixture(t)
	subject := customeridentity.DexSubject("invitation-session-customer", customeridentity.ZitadelConnectorID)
	b.as(subject)
	b.finish(b.startInvited(subject, "workspace-one", "client"))
	b.invite(subject, "workspace-two", "client")
	status := switchWorkspaceAfterRead(t, b, "workspace-two", "SELECT COALESCE(min(client_id),'')", func(context.Context) {
		interrupt(b)
	})
	if status != http.StatusForbidden {
		t.Fatalf("the interrupted invitation returned %d", status)
	}
	assertWorkspaceInvitationPending(t, b, subject)
}

func switchWorkspaceAfterRead(t *testing.T, b *browserFixture, workspace, checkpoint string, interrupt func(context.Context)) int {
	t.Helper()
	form := url.Values{"workspace": {workspace}, "csrf_token": {b.csrf("/portal/workspaces?lang=en")}}
	pause := installCompletedRead(t, b, checkpoint)
	resume := onceRelease(pause.release)
	defer resume()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	response := make(chan int, 1)
	go func() {
		status, _, _ := b.request("POST", "/portal/workspaces/open?lang=en", form, b.site.URL)
		response <- status
	}()
	select {
	case <-pause.blocked:
	case <-ctx.Done():
		t.Fatal("the workspace switch did not reach the database checkpoint")
	}
	interrupt(ctx)
	resume()
	select {
	case status := <-response:
		return status
	case <-ctx.Done():
		t.Fatal("the interrupted workspace switch did not complete")
		return 0
	}
}

func assertWorkspaceInvitationPending(t *testing.T, b *browserFixture, subject string) {
	t.Helper()
	if got := b.memberships(subject, "client"); got != 1 {
		t.Fatalf("the interrupted request created a new membership: %d total", got)
	}
	var pending bool
	if err := b.pool.QueryRow(t.Context(), `SELECT EXISTS (
 SELECT 1 FROM portal_invitations WHERE issuer=$1 AND subject=$2 AND client_id='workspace-two' AND NOT revoked)`,
		b.f.issuer, subject).Scan(&pending); err != nil || !pending {
		t.Fatalf("the interrupted request consumed the invitation: %v", err)
	}
}

func TestWorkspaceSwitchCannotReplaceSignedOutSession(t *testing.T) {
	b := newBrowserFixture(t)
	subject := customeridentity.DexSubject("workspace-switch-customer", customeridentity.ZitadelConnectorID)
	b.as(subject)
	b.finish(b.startInvited(subject, "workspace-one", "client"))
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	if _, err := b.pool.Exec(ctx, `INSERT INTO portal_memberships(issuer,subject,client_id,role)
 VALUES($1,$2,'workspace-two','client')`, b.f.issuer, subject); err != nil {
		t.Fatal(err)
	}
	form := url.Values{"workspace": {"workspace-two"}, "csrf_token": {b.csrf("/portal/workspaces?lang=en")}}
	logout, err := b.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = logout.Rollback(context.Background()) }()
	var logoutPID int32
	if err := logout.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&logoutPID); err != nil {
		t.Fatal(err)
	}
	key := base64.RawURLEncoding.EncodeToString(digest(b.cookie().Value))
	if tag, err := logout.Exec(ctx, `DELETE FROM portal_sessions WHERE token=$1`, key); err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("fixture could not delete the original session: %v", err)
	}
	result := make(chan int, 1)
	go func() {
		status, _, _ := b.request("POST", "/portal/workspaces/open?lang=en", form, b.site.URL)
		result <- status
	}()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
waiting:
	for {
		select {
		case status := <-result:
			t.Fatalf("workspace switch returned %d before reaching the session lock", status)
		case <-ctx.Done():
			t.Fatal("workspace switch did not reach the session lock")
		case <-tick.C:
			var blocked bool
			if err := b.pool.QueryRow(ctx, `SELECT EXISTS (
 SELECT 1 FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid)))`, logoutPID).Scan(&blocked); err != nil {
				t.Fatal(err)
			}
			if blocked {
				break waiting
			}
		}
	}
	if err := logout.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case status := <-result:
		if status != http.StatusForbidden {
			t.Fatalf("workspace switch after sign-out returned %d", status)
		}
	case <-ctx.Done():
		t.Fatal("workspace switch did not finish after sign-out")
	}
}

func TestRequestHistoryAndReceiptNameTheSelectedWorkspace(t *testing.T) {
	b := newBrowserFixture(t)
	requestFlag(t, b, true)
	fixtureNamedWorkspaces(t, b, "request-history-workspace-customer")
	firstID, secondID := secret(), secret()
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_requests (id,client_id,submission_key,product,title,brief)
 VALUES ($1,'first-workspace',$2,'website','First project','Fictional request'),
 ($3,'second-workspace',$4,'website','Second project','Fictional request')`, firstID, secret(), secondID, secret())

	checkWorkspace := func(lang, id, label, name, otherName string) {
		t.Helper()
		for _, path := range []string{"/portal/requests", "/portal/requests/" + id} {
			page := mustPage(t, b, path+"?lang="+lang)
			if !strings.Contains(page, `<p class="client-workspace">`+label+` <strong>`+name+`</strong></p>`) || strings.Contains(page, otherName) {
				t.Errorf("the %s request page %s did not show only the selected workspace", lang, path)
			}
		}
	}
	checkWorkspace("en", firstID, "Workspace", "First Studio", "Second Studio")

	selection := url.Values{"workspace": {"second-workspace"}, "csrf_token": {b.csrf("/portal/workspaces?lang=da")}}
	if status, _, _ := b.request(http.MethodPost, "/portal/workspaces/open?lang=da", selection, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("could not open the second workspace: %d", status)
	}
	checkWorkspace("da", secondID, "Arbejdsområde", "Second Studio", "First Studio")
	if status, page, _ := b.request(http.MethodGet, "/portal/requests/"+firstID+"?lang=da", nil, ""); status != http.StatusNotFound || strings.Contains(page, "First Studio") {
		t.Fatalf("a receipt from the previous workspace returned %d or disclosed its workspace name", status)
	}
}

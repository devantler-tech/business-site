package identity

import (
	"context"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestOperatorInvitesExistingMemberToSecondWorkspace(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	sender := new(fakeMailer)
	if err := b.svc.EnableMail(sender); err != nil {
		t.Fatal(err)
	}
	customer := customeridentity.DexSubject("customer-42", customeridentity.ZitadelConnectorID)
	b.signOut()
	b.as(customer)
	b.finish(b.startInvited(customer, "first-workspace", "client"))
	b.signOut()
	b.as(operatorSubject)
	b.finish(b.startAt(operatorLink))

	created := inviteDirectory(t, b, true, false, nil)
	form := invitationForm(b)
	create := url.Values{"workspace": {form.Get("workspace")}, "csrf_token": {b.csrf("/portal/operator/customers")}}
	if status, _, _ := b.request(http.MethodPost, operatorAPIRoot+"/workspaces", create, b.site.URL); status != http.StatusOK {
		t.Fatalf("creating the second workspace returned %d", status)
	}
	create.Set("name", "Studio East")
	if status, _, _ := b.request(http.MethodPost, operatorAPIRoot+"/workspaces/rename", create, b.site.URL); status != http.StatusOK {
		t.Fatalf("naming the second workspace returned %d", status)
	}
	if status, _, _ := b.request(http.MethodPost, operatorAPIRoot+"/invitations?focus=workspace&lang=da", form, b.site.URL); status != http.StatusOK {
		t.Fatalf("inviting an existing workspace member returned %d", status)
	}
	if err := b.svc.SendQueuedMail(t.Context()); err != nil {
		t.Fatal(err)
	}
	mail := sender.messages()
	if created.Load() != 0 || len(mail) != 1 || mail[0].To != form.Get("email") {
		t.Fatal("the existing account did not get one email about the new workspace")
	}
	if !strings.Contains(mail[0].Body, "Arbejdsområde: Studio East\n") ||
		!strings.Contains(mail[0].Body, "Acceptér invitation under Arbejdsområder") ||
		strings.Contains(mail[0].Body, "first-workspace") {
		t.Fatal("the Danish invitation did not name the intended workspace and explain how to accept it")
	}

	b.signOut()
	b.as(customer)
	callback := b.startAt(workspaceInvitationEntry(t, b.site.URL, mail[0].Body, "/portal/?lang=da"))
	if status, _, headers := b.request(http.MethodGet, callback, nil, ""); status != http.StatusSeeOther || headers.Get("Location") != "/portal/?lang=da" {
		t.Fatalf("the email did not complete the shared sign-in in Danish: %d", status)
	}
	const choices = "/portal/workspaces?lang=da"
	status, body, _ := b.request(http.MethodGet, choices, nil, "")
	if status != http.StatusOK || !strings.Contains(body, "first-workspace") ||
		!strings.Contains(body, "Studio East") || !strings.Contains(body, "Acceptér invitation") {
		t.Fatalf("the Danish workspace picker did not show both workspaces and the invitation action: %d", status)
	}
	open := url.Values{"workspace": {form.Get("workspace")}, "csrf_token": {b.csrf(choices)}}
	if status, _, _ := b.request(http.MethodPost, "/portal/workspaces/open?lang=da", open, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("opening the invited workspace returned %d", status)
	}
	if got := b.memberships(customer, "client"); got != 2 {
		t.Fatalf("the customer has %d memberships after accepting a second invitation", got)
	}
}

func TestReturningCustomerReceivesWorkspaceInvitation(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	ctx := t.Context()
	sender := new(fakeMailer)
	if err := b.svc.EnableMail(sender); err != nil {
		t.Fatal(err)
	}
	created := inviteDirectory(t, b, false, false, nil)
	form := invitationForm(b)
	if status, _, _ := b.request("POST", operatorAPIRoot+"/invitations", form, b.site.URL); status != http.StatusOK {
		t.Fatalf("initial invite returned %d", status)
	}
	if err := b.svc.SendQueuedMail(ctx); err != nil || len(sender.messages()) != 0 || created.Load() != 1 {
		t.Fatalf("new account did not rely on the native setup email: %v", err)
	}
	customer := customeridentity.DexSubject("customer-42", customeridentity.ZitadelConnectorID)
	operatorJar := b.client.Jar
	b.client.Jar, _ = cookiejar.New(nil)
	b.as(customer)
	b.finish(b.start())
	customerJar := b.client.Jar
	b.client.Jar = operatorJar
	token := b.csrf("/portal/operator/customers")
	closeForm := url.Values{"workspace": {"client-b"}, "confirm": {"client-b"}, "csrf_token": {token}}
	if status, _, _ := b.request("POST", operatorAPIRoot+"/workspaces/delete", closeForm, b.site.URL); status != http.StatusOK {
		t.Fatalf("closing former workspace returned %d", status)
	}
	if _, err := b.pool.Exec(ctx, `INSERT INTO portal_workspaces(id) VALUES('new-workspace');
 INSERT INTO portal_workspace_settings(workspace_id,display_name) VALUES('new-workspace','New studio')`); err != nil {
		t.Fatal(err)
	}
	created = inviteDirectory(t, b, true, false, nil)
	form.Set("workspace", "new-workspace")
	form.Set("csrf_token", token)
	path := operatorAPIRoot + "/invitations?focus=workspace&lang=en"
	for range 2 {
		if status, _, _ := b.request("POST", path, form, b.site.URL); status != http.StatusOK {
			t.Fatalf("returning customer invitation returned %d", status)
		}
	}
	if created.Load() != 0 {
		t.Fatal("the provider account was replaced")
	}
	const workspacePage = "/portal/operator/customers?lang=en&workspace=new-workspace"
	if status, page, _ := b.request("GET", workspacePage, nil, ""); status != http.StatusOK || !strings.Contains(page, "Email pending") {
		t.Fatalf("the workspace did not show a pending email: %d", status)
	}
	sender.fail = true
	if err := b.svc.SendQueuedMail(ctx); err == nil {
		t.Fatal("SMTP failure was reported as delivery")
	}
	if status, page, _ := b.request("GET", workspacePage, nil, ""); status != http.StatusOK || !strings.Contains(page, "Retrying email") {
		t.Fatalf("the workspace did not show that delivery would retry: %d", status)
	}
	rename := url.Values{"workspace": {"new-workspace"}, "name": {"Studio North"}, "csrf_token": {token}}
	if status, _, _ := b.request(http.MethodPost, operatorAPIRoot+"/workspaces/rename", rename, b.site.URL); status != http.StatusOK {
		t.Fatalf("renaming the workspace while its email was queued returned %d", status)
	}
	sender.fail = false
	for range 2 {
		if err := b.svc.SendQueuedMail(ctx); err != nil {
			t.Fatal(err)
		}
	}
	mail := sender.messages()
	if len(mail) != 1 || mail[0].To != form.Get("email") {
		t.Fatalf("returning customer did not receive a single portal invitation: %d messages", len(mail))
	}
	if status, page, _ := b.request("GET", workspacePage, nil, ""); status != http.StatusOK || !strings.Contains(page, "Email sent") {
		t.Fatalf("the workspace did not show delivery: %d", status)
	}

	if !strings.Contains(mail[0].Body, "Workspace: Studio North\n") ||
		!strings.Contains(mail[0].Body, "go to Workspaces and choose Accept invitation") ||
		strings.Contains(mail[0].Body, "New studio") || strings.Contains(mail[0].Body, "new-workspace") {
		t.Fatal("the English invitation did not use the current display name and explain how to accept it")
	}
	entry := workspaceInvitationEntry(t, b.site.URL, mail[0].Body, "/portal/?lang=en")
	b.client.Jar = customerJar
	status, page, _ := b.request(http.MethodGet, entry, nil, "")
	if status != http.StatusOK || !strings.Contains(page, "Studio North") || !strings.Contains(page, "Accept invitation") {
		t.Fatalf("the email did not open the invitation in the customer's existing session: %d", status)
	}
	open := url.Values{"workspace": {"new-workspace"}, "csrf_token": {b.csrf(entry)}}
	if status, _, _ := b.request(http.MethodPost, "/portal/workspaces/open?lang=en", open, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the signed-in customer could not accept the invitation: %d", status)
	}
	status, page, _ = b.request("GET", "/portal/", nil, "")
	if status != http.StatusOK || !strings.Contains(page, "Studio North") || strings.Contains(page, "client-b") {
		t.Fatalf("accepting the invitation did not open the new workspace: %d", status)
	}
}

func workspaceInvitationEntry(t *testing.T, origin, body, wantPath string) string {
	t.Helper()
	_, link, found := strings.Cut(strings.TrimSpace(body), "\n\n")
	link, _, _ = strings.Cut(link, "\n\n")
	entry, sameSite := strings.CutPrefix(link, origin)
	if !found || !sameSite || entry != wantPath {
		t.Fatal("the invitation did not link to the expected localized portal entry")
	}
	return entry
}

type mailerFunc func(context.Context, mail.Message) error

func (send mailerFunc) Send(ctx context.Context, message mail.Message) error {
	return send(ctx, message)
}

func queueReturningCustomerNotice(t *testing.T, send mailerFunc) *browserFixture {
	t.Helper()
	b := newOperatorBrowserFixture(t)
	inviteDirectory(t, b, true, false, nil)
	if err := b.svc.EnableMail(send); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := b.request("POST", operatorAPIRoot+"/invitations", invitationForm(b), b.site.URL); status != http.StatusOK {
		t.Fatalf("returning customer invitation returned %d", status)
	}
	return b
}

func TestWorkspaceInvitationHoldsUnconfirmedMail(t *testing.T) {
	ctx := t.Context()
	attempts := 0
	b := queueReturningCustomerNotice(t, func(_ context.Context, message mail.Message) error {
		attempts++
		if !strings.Contains(message.Body, "invited to a workspace") || strings.Contains(message.Body, "client-b") ||
			strings.Contains(message.Body, "Workspace:") {
			t.Error("an invitation to an unnamed workspace must use the generic wording")
		}
		return mail.ErrDeliveryUnconfirmed
	})
	if err := b.svc.SendQueuedMail(ctx); !errors.Is(err, mail.ErrDeliveryUnconfirmed) {
		t.Fatalf("the worker did not report unconfirmed delivery: %v", err)
	}
	if err := b.svc.SendQueuedMail(ctx); err != nil || attempts != 1 {
		t.Fatalf("the worker sent the unconfirmed invitation again: attempts=%d err=%v", attempts, err)
	}
	const workspacePage = "/portal/operator/customers?lang=en&workspace=client-b"
	if status, page, _ := b.request("GET", workspacePage, nil, ""); status != http.StatusOK || !strings.Contains(page, "Email delivery unconfirmed") {
		t.Fatalf("the workspace did not distinguish unconfirmed delivery: %d", status)
	}
}

func TestWorkspaceInvitationHoldsInterruptedDelivery(t *testing.T) {
	attempts := 0
	var b *browserFixture
	b = queueReturningCustomerNotice(t, func(context.Context, mail.Message) error {
		attempts++
		// SMTP accepted the message, then the worker lost its database connection.
		var ended bool
		if err := b.pool.QueryRow(t.Context(), `SELECT bool_and(pg_terminate_backend(pid)) FROM pg_stat_activity
 WHERE datname=current_database() AND usename=current_user AND state='idle in transaction'`).Scan(&ended); err != nil || !ended {
			t.Errorf("the worker's connection was not ended: %t, %v", ended, err)
		}
		return nil
	})
	if err := b.svc.SendQueuedMail(t.Context()); err == nil || attempts != 1 {
		t.Fatalf("the interrupted attempt did not occur: attempts=%d err=%v", attempts, err)
	}
	if err := b.svc.SendQueuedMail(t.Context()); err != nil || attempts != 1 {
		t.Fatalf("the worker replayed an interrupted delivery: attempts=%d err=%v", attempts, err)
	}
	var oldWorkerError *pgconn.PgError
	_, err := b.pool.Exec(t.Context(), `UPDATE portal_workspace_invitation_notices SET last_attempt_at=clock_timestamp()`)
	if !errors.As(err, &oldWorkerError) || oldWorkerError.Code != "23514" {
		t.Fatalf("the older worker could retry a held notice: %v", err)
	}
}

func TestWorkspaceInvitationStopsAfterThreeRefusals(t *testing.T) {
	refused := errors.New("fixture recipient refused")
	attempts := 0
	b := queueReturningCustomerNotice(t, func(context.Context, mail.Message) error {
		attempts++
		return refused
	})
	for range 3 {
		if err := b.svc.SendQueuedMail(t.Context()); !errors.Is(err, refused) {
			t.Fatalf("the worker did not report the refusal: %v", err)
		}
	}
	if err := b.svc.SendQueuedMail(t.Context()); err != nil || attempts != 3 {
		t.Fatalf("the worker retried past the limit: attempts=%d err=%v", attempts, err)
	}
	const workspacePage = "/portal/operator/customers?lang=en&workspace=client-b"
	if status, page, _ := b.request("GET", workspacePage, nil, ""); status != http.StatusOK || !strings.Contains(page, "Email failed after three attempts") {
		t.Fatalf("the workspace did not show the retry limit: %d", status)
	}
}

const invitationRetryPage = "/portal/operator/customers?lang=en&workspace=client-b"
const invitationRetryPath = operatorAPIRoot + "/invitations/retry-email?focus=workspace"

func invitationRetryForm(t *testing.T, b *browserFixture) (url.Values, time.Time) {
	t.Helper()
	var expires time.Time
	if err := b.pool.QueryRow(t.Context(), "SELECT expires_at FROM portal_invitations WHERE client_id='client-b' AND NOT revoked").Scan(&expires); err != nil {
		t.Fatal(err)
	}
	subject := customeridentity.DexSubject("customer-42", customeridentity.ZitadelConnectorID)
	return url.Values{"workspace": {"client-b"}, "subject": {subject}, "expires": {expires.Format(time.RFC3339Nano)}, "csrf_token": {b.csrf(invitationRetryPage)}}, expires
}

func TestWorkspaceInvitationOperatorRetriesAConfirmedFailureOnce(t *testing.T) {
	ctx := t.Context()
	refused := errors.New("fixture recipient refused")
	var messages []mail.Message
	b := queueReturningCustomerNotice(t, func(_ context.Context, message mail.Message) error {
		messages = append(messages, message)
		if len(messages) <= 3 {
			return refused
		}
		return nil
	})
	form, expires := invitationRetryForm(t, b)
	retry := func(want int) {
		t.Helper()
		if status, _, _ := b.request(http.MethodPost, invitationRetryPath, form, b.site.URL); status != want {
			t.Errorf("retry returned %d, want %d", status, want)
		}
	}
	retry(http.StatusBadRequest)
	for range 3 {
		if err := b.svc.SendQueuedMail(ctx); !errors.Is(err, refused) {
			t.Fatalf("the worker did not report the refusal: %v", err)
		}
	}
	// Replay the upgrade with the three delivery failures already recorded.
	owner := migrationDB(t)
	rewindWorkspaceInvitationEmailRetryFixture(t, owner)
	applyFixtureMigrationsWithRuntimeGrants(t, owner, b.pool, 103)
	if err := CheckRuntimeRole(ctx, b.pool); err != nil {
		t.Fatal(err)
	}
	for _, page := range []struct{ path, retryLabel string }{
		{invitationRetryPage, "Retry email"},
		{"/portal/operator/customers?lang=da&workspace=client-b", "Prøv at sende igen"},
	} {
		if status, body, _ := b.request(http.MethodGet, page.path, nil, ""); status != http.StatusOK ||
			!strings.Contains(body, "/invitations/retry-email") || !strings.Contains(body, page.retryLabel) {
			t.Errorf("failed invitation did not offer a retry at %s: %d", page.path, status)
		}
	}
	form.Set("expires", expires.Add(-time.Hour).Format(time.RFC3339Nano))
	retry(http.StatusBadRequest)
	form.Set("expires", expires.Format(time.RFC3339Nano))
	form.Set("workspace", "other-workspace")
	retry(http.StatusBadRequest)
	form.Set("workspace", "client-b")
	form.Set("recipient", "different@example.test")
	retry(http.StatusBadRequest)
	form.Del("recipient")
	token := form.Get("csrf_token")
	form.Del("csrf_token")
	retry(http.StatusForbidden)
	form.Set("csrf_token", token)
	status, headers := managementNativeRequest(b, invitationRetryPath+"&lang=da", form)
	const retryLocation = "/portal/operator/customers?lang=da&workspace=client-b"
	if status != http.StatusSeeOther || headers.Get("Location") != retryLocation+"#operator-pending" {
		t.Fatalf("the retry did not return to pending invitations: %d %q", status, headers.Get("Location"))
	}
	if status, page, _ := b.request(http.MethodGet, retryLocation, nil, ""); status != http.StatusOK ||
		!strings.Contains(page, "Sender igen") || strings.Contains(page, "/invitations/retry-email") {
		t.Fatalf("the workspace did not show the queued retry: %d", status)
	}
	retry(http.StatusBadRequest)
	if len(messages) != 3 {
		t.Fatal("the operator request sent email synchronously")
	}
	if err := b.svc.SendQueuedMail(ctx); err != nil || len(messages) != 4 {
		t.Fatalf("the queued retry sent %d total messages: %v", len(messages), err)
	}
	if messages[0].ID != messages[3].ID || messages[0].To != messages[3].To {
		t.Fatal("the retry changed the message identity or recipient")
	}
	retry(http.StatusBadRequest)
	var count int
	if err := b.pool.QueryRow(ctx, `SELECT count(*) FROM portal_operator_audit
 WHERE action='invitations.retry-email' AND outcome='allowed' AND target=$1`, form.Get("subject")).Scan(&count); err != nil || count != 1 {
		t.Fatalf("expected one recorded operator retry: %d %v", count, err)
	}
	var after time.Time
	if err := b.pool.QueryRow(ctx, "SELECT expires_at FROM portal_invitations WHERE client_id='client-b' AND NOT revoked").Scan(&after); err != nil || !after.Equal(expires) {
		t.Fatalf("the invitation expiry changed: %v", err)
	}
}

func TestWorkspaceInvitationOperatorCannotRetryUnconfirmedDelivery(t *testing.T) {
	refused := errors.New("fixture recipient refused")
	attempts := 0
	b := queueReturningCustomerNotice(t, func(context.Context, mail.Message) error {
		attempts++
		if attempts < 3 {
			return refused
		}
		return mail.ErrDeliveryUnconfirmed
	})
	for _, outcome := range []error{refused, refused, mail.ErrDeliveryUnconfirmed} {
		if err := b.svc.SendQueuedMail(t.Context()); !errors.Is(err, outcome) {
			t.Fatalf("delivery returned %v, want %v", err, outcome)
		}
	}
	form, _ := invitationRetryForm(t, b)
	if status, page, _ := b.request(http.MethodGet, invitationRetryPage, nil, ""); status != http.StatusOK ||
		!strings.Contains(page, "Email delivery unconfirmed") || strings.Contains(page, "/invitations/retry-email") {
		t.Fatalf("an unconfirmed delivery exposed a retry action: %d", status)
	}
	if status, _, _ := b.request(http.MethodPost, invitationRetryPath, form, b.site.URL); status != http.StatusBadRequest {
		t.Fatalf("an unconfirmed delivery could be retried: %d", status)
	}
	if err := b.svc.SendQueuedMail(t.Context()); err != nil || attempts != 3 {
		t.Fatalf("the unconfirmed invitation was replayed: %d attempts, %v", attempts, err)
	}
}

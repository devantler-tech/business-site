package identity

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/jackc/pgx/v5"
)

type fixtureAccountDeletion struct {
	CustomerDirectory
	journal *fixtureDeletionJournal
	current CustomerDeletionTarget
	calls   int
	effects int
	err     error
}

type fixtureDeletionJournal struct {
	issuer     string
	target     CustomerDeletionTarget
	confirmed  CustomerDeletionTarget
	err        error
	confirmErr error
}

func (j *fixtureDeletionJournal) RecordDeletionIntent(_ context.Context, issuer string, target CustomerDeletionTarget) error {
	if j.err != nil {
		return j.err
	}
	if j.issuer != "" && (j.issuer != issuer || j.target != target) {
		return errors.New("fixture journal refused an altered deletion target")
	}
	j.issuer, j.target = issuer, target
	return nil
}

func (j *fixtureDeletionJournal) RecordDeletionConfirmation(_ context.Context, issuer string, target CustomerDeletionTarget) error {
	if j.confirmErr != nil {
		return j.confirmErr
	}
	if j.issuer != issuer || j.target != target {
		return errors.New("fixture could not confirm the original deletion record")
	}
	j.confirmed = target
	return nil
}

func fixtureDeletionTarget(id string) CustomerDeletionTarget {
	return CustomerDeletionTarget{
		UserID: id, Organization: "fixture-customers",
		CreatedAt: time.Date(2021, time.November, 1, 12, 0, 0, 123456789, time.UTC),
	}
}

func (f *fixtureAccountDeletion) Account(_ context.Context, id string) (customeridentity.Account, error) {
	if f.effects != 0 {
		return customeridentity.Account{}, ErrDenied
	}
	return customeridentity.Account{ID: id, Profile: customeridentity.Profile{Name: "Fixture Customer", Email: "fixture@example.test"}}, nil
}

func (f *fixtureAccountDeletion) AuthorizeDeletion(_ context.Context, id string) (CustomerDeletionTarget, error) {
	if id != f.current.UserID {
		return CustomerDeletionTarget{}, ErrDenied
	}
	return f.current, nil
}

func (f *fixtureAccountDeletion) DeleteCustomerAccount(_ context.Context, target CustomerDeletionTarget, allowed func() bool) error {
	if target != f.current || f.journal.target != target || !allowed() {
		return ErrDenied
	}
	f.calls++
	if f.err == nil && f.effects == 0 {
		f.effects++
	}
	return f.err
}

func TestDeleteCustomerAccountRequiresVerifiedProviderRemoval(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	subject := customeridentity.DexSubject("fixture-deletion", customeridentity.ZitadelConnectorID)
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_memberships(issuer,subject,client_id,role)
 VALUES ($1,$2,'client-a','client'),($1,$2,'client-b','client')`, b.f.issuer, subject); err != nil {
		t.Fatal(err)
	}
	b.invite(subject, "client-c", "client")
	operatorJar := b.client.Jar
	b.client.Jar, _ = cookiejar.New(nil)
	b.as(subject)
	b.finish(b.start())
	customerJar := b.client.Jar
	b.client.Jar = operatorJar
	journal := &fixtureDeletionJournal{err: errors.New("fixture journal unavailable")}
	original := fixtureDeletionTarget("fixture-deletion")
	provider := &fixtureAccountDeletion{
		CustomerDirectory: &managementDirectory{}, journal: journal, current: original,
		err: errors.New("fixture provider unavailable"),
	}
	if err := b.svc.LinkCustomerDirectory(provider); err != nil {
		t.Fatal(err)
	}
	if err := b.svc.LinkCustomerAccountDeletion(provider, nil); !errors.Is(err, ErrDenied) {
		t.Fatalf("account deletion was linked without independent recovery: %v", err)
	}
	detail := customerAccountsPath + "?lang=en&account=" + subject
	if status, page, _ := b.request("GET", detail, nil, ""); status != http.StatusOK || strings.Contains(page, "Delete customer account") {
		t.Fatalf("the default directory offered provider deletion: %d", status)
	}
	path := operatorAPIRoot + "/customers/delete-account"
	form := url.Values{"subject": {subject}, "confirm": {"DELETE"}, "csrf_token": {b.csrf("/portal/")}}
	if status, _, _ := b.request("POST", path, form, b.site.URL); status == http.StatusOK {
		t.Fatal("the default directory admitted provider deletion")
	}
	if err := b.svc.LinkCustomerAccountDeletion(provider, journal); err != nil {
		t.Fatal(err)
	}
	if status, page, _ := b.request("GET", detail+"&view=delete-account", nil, ""); status != http.StatusOK ||
		!strings.Contains(page, "Delete customer account") || !strings.Contains(page, "Fixture Customer") ||
		!strings.Contains(page, "Type DELETE to confirm") {
		t.Fatalf("the account deletion confirmation was incomplete: %d", status)
	}
	danishDetail := customerAccountsPath + "?lang=da&account=" + subject + "&view=delete-account"
	if status, page, _ := b.request("GET", danishDetail, nil, ""); status != http.StatusOK ||
		!strings.Contains(page, "Slet kundens konto") || !strings.Contains(page, "alle åbne invitationer fjernes") {
		t.Fatalf("the Danish account deletion confirmation was incomplete: %d", status)
	}
	protected := url.Values{"subject": {operatorSubject}, "confirm": {"DELETE"}, "csrf_token": form["csrf_token"]}
	if status, _, _ := b.request("POST", path, protected, b.site.URL); status != http.StatusBadRequest || provider.calls != 0 {
		t.Fatalf("operator identity reached customer account deletion: %d", status)
	}
	badConfirmation := url.Values{"subject": {subject}, "confirm": {"remove"}, "csrf_token": form["csrf_token"]}
	if status, _, _ := b.request("POST", path, badConfirmation, b.site.URL); status != http.StatusBadRequest || provider.calls != 0 {
		t.Fatalf("incorrect account confirmation reached provider removal: %d", status)
	}
	if status, _, _ := b.request("POST", path, form, b.site.URL); status != http.StatusServiceUnavailable || provider.calls != 0 {
		t.Fatalf("unrecorded deletion reached the sign-in provider: %d", status)
	}
	journal.err = nil
	provider.current.CreatedAt = original.CreatedAt.Add(time.Nanosecond)
	if status, _, _ := b.request("POST", path, form, b.site.URL); status != http.StatusServiceUnavailable || provider.calls != 0 ||
		journal.target != original || journal.confirmed != (CustomerDeletionTarget{}) {
		t.Fatalf("retry under a reused identity did not preserve the original deletion target: %d", status)
	}
	provider.current = original
	if status, _, _ := b.request("POST", path, form, b.site.URL); status != http.StatusServiceUnavailable || provider.calls != 1 ||
		journal.issuer != b.f.issuer || journal.target != original || journal.confirmed != (CustomerDeletionTarget{}) {
		t.Fatalf("unconfirmed provider removal appeared successful: %d", status)
	}
	var accessEnded bool
	if err := b.pool.QueryRow(t.Context(), `SELECT
 NOT EXISTS (SELECT 1 FROM portal_memberships WHERE issuer=$1 AND subject=$2)
 AND NOT EXISTS (SELECT 1 FROM portal_invitations WHERE issuer=$1 AND subject=$2 AND NOT revoked)
 AND EXISTS (SELECT 1 FROM portal_customer_deletions WHERE issuer=$1 AND subject=$2 AND confirmed_at IS NULL)`,
		b.f.issuer, subject).Scan(&accessEnded); err != nil || !accessEnded {
		t.Fatalf("provider failure left stale workspace access or lost the deletion intent: %v", err)
	}
	pending := Invitation{Issuer: b.f.issuer, Subject: subject, ClientID: "client-d", Role: "client", Expires: time.Now().Add(time.Hour)}
	if err := b.svc.Invite(t.Context(), pending); !errors.Is(err, ErrDenied) {
		t.Fatalf("pending deletion allowed re-invitation of the old identity: %v", err)
	}

	b.client.Jar = customerJar
	if status, _, _ := b.request("GET", "/portal/workspaces?lang=en", nil, ""); status != http.StatusForbidden {
		t.Fatalf("pending deletion left the old session usable: %d", status)
	}
	b.client.Jar = operatorJar
	provider.err = nil
	journal.confirmErr = errors.New("fixture confirmation unavailable")
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, b.site.URL+path+"?lang=da", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Accept", "text/html")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Origin", b.site.URL)
	response, err := b.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusServiceUnavailable || provider.effects != 1 ||
		journal.confirmed != (CustomerDeletionTarget{}) {
		t.Fatalf("provider removal without an independent confirmation appeared complete: %d", response.StatusCode)
	}
	body, err := io.ReadAll(response.Body)
	if err != nil || !strings.Contains(string(body), `href="/portal/operator/customer-accounts?lang=da&amp;view=pending-deletions"`) {
		t.Fatal("an unconfirmed deletion did not offer direct access to the pending deletions", err)
	}
	var pendingConfirmation bool
	if err := b.pool.QueryRow(t.Context(), `SELECT confirmed_at IS NULL
 FROM portal_customer_deletions WHERE issuer=$1 AND subject=$2`, b.f.issuer, subject).Scan(&pendingConfirmation); err != nil || !pendingConfirmation {
		t.Fatalf("missing independent confirmation was not recoverable: %v", err)
	}
	pendingView := customerAccountsPath + "?lang=en&view=pending-deletions"
	if status, page, _ := b.request("GET", pendingView, nil, ""); status != http.StatusOK ||
		!strings.Contains(page, "Pending account deletions") || !strings.Contains(page, "Retry deletion") ||
		!strings.Contains(page, `name="subject" value="`+subject+`"`) || strings.Contains(page, `>`+subject+`<`) {
		t.Fatalf("the unfinished deletion cannot be recovered from Customers: %d", status)
	}
	if status, page, _ := b.request("GET", customerAccountsPath+"?lang=da&view=pending-deletions", nil, ""); status != http.StatusOK ||
		!strings.Contains(page, "Ventende kontosletninger") || !strings.Contains(page, "Prøv sletningen igen") {
		t.Fatalf("the Danish retry view was incomplete: %d", status)
	}
	journal.confirmErr = nil
	form.Set("confirm", "RETRY")
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_memberships(issuer,subject,client_id,role)
 VALUES ($1,$2,'operator-control','operator')`, b.f.issuer, subject); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := b.request("POST", path, form, b.site.URL); status == http.StatusOK || provider.calls != 2 {
		t.Fatalf("retry reached a target with operator access: %d", status)
	}
	if _, err := b.pool.Exec(t.Context(), `DELETE FROM portal_memberships WHERE issuer=$1 AND subject=$2 AND role='operator'`, b.f.issuer, subject); err != nil {
		t.Fatal(err)
	}
	form.Set("csrf_token", b.csrf(pendingView))
	if status, headers := managementNativeRequest(b, path+"?lang=en", form); status != http.StatusSeeOther ||
		headers.Get("Location") != pendingView || provider.calls != 3 || provider.effects != 1 || journal.confirmed != original {
		t.Fatalf("retry did not confirm deletion: status=%d attempts=%d", status, provider.calls)
	}
	if status, result, _ := b.request("POST", path, form, b.site.URL); status != http.StatusOK ||
		!strings.Contains(result, `"deleted":true`) || provider.calls != 3 {
		t.Fatalf("completed deletion repeated the provider operation: %d", status)
	}
	if status, page, _ := b.request("GET", pendingView, nil, ""); status != http.StatusOK || strings.Contains(page, "Retry deletion") {
		t.Fatalf("completed deletion remained in the retry view: %d", status)
	}
	form.Set("subject", customeridentity.DexSubject("never-requested", customeridentity.ZitadelConnectorID))
	if status, _, _ := b.request("POST", path, form, b.site.URL); status != http.StatusBadRequest || provider.calls != 3 {
		t.Fatalf("retry attempted a new deletion: %d", status)
	}
	b.signOut()
	b.as(subject)
	b.refused(b.start())
}

func TestWorkspaceSwitchRefusesAnAccountDeletedAfterMembershipRead(t *testing.T) {
	b := newBrowserFixture(t)
	target := fixtureDeletionTarget("fixture-switch-deletion")
	subject := customeridentity.DexSubject(target.UserID, customeridentity.ZitadelConnectorID)
	b.as(subject)
	b.finish(b.startInvited(subject, "first", "client"))
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_memberships(issuer,subject,client_id,role)
 VALUES($1,$2,'second','client')`, b.f.issuer, subject); err != nil {
		t.Fatal(err)
	}
	status := switchWorkspaceAfterRead(t, b, "second", "SELECT m.incarnation::text FROM portal_memberships", func(ctx context.Context) {
		if err := pgx.BeginFunc(ctx, b.pool, func(tx pgx.Tx) error {
			if err := lockIdentity(ctx, tx, b.f.issuer, subject); err != nil {
				return err
			}
			return stageCustomerAccountAccessRemoval(ctx, tx, b.f.issuer, subject, target)
		}); err != nil {
			t.Fatal(err)
		}
	})
	if status != http.StatusForbidden {
		t.Fatalf("switching a deleted account returned %d", status)
	}
}

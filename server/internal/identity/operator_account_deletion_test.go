package identity

import (
	"context"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/jackc/pgx/v5"
	"golang.org/x/net/html"
)

const (
	fixtureCustomerDeletionDialogID = "customer-account-delete-dialog"
	fixtureCustomerDeletionTrigger  = "data-customer-account-delete"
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

func (f *fixtureAccountDeletion) DeleteCustomerAccount(_ context.Context, target CustomerDeletionTarget, _ string, allowed func() bool) error {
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
	if status, page, _ := b.request("GET", detail, nil, ""); status != http.StatusOK || strings.Contains(page, "Delete customer account") ||
		strings.Contains(page, fixtureCustomerDeletionDialogID) || strings.Contains(page, fixtureCustomerDeletionTrigger) {
		t.Fatalf("the default directory offered provider deletion: %d", status)
	}
	if status, _, _ := b.request("GET", detail+"&view=delete-account", nil, ""); status != http.StatusBadRequest {
		t.Fatalf("the default directory admitted the standalone deletion confirmation: %d", status)
	}
	path := operatorAPIRoot + "/customers/delete-account"
	form := url.Values{"subject": {subject}, "confirm": {"DELETE"}, "csrf_token": {b.csrf("/portal/")}}
	if status, _, _ := b.request("POST", path, form, b.site.URL); status == http.StatusOK {
		t.Fatal("the default directory admitted provider deletion")
	}
	if err := b.svc.LinkCustomerAccountDeletion(provider, journal); err != nil {
		t.Fatal(err)
	}
	checkCustomerAccountDeletionViews(t, b, path, subject)
	if page := mustPage(t, b, detail+"&view=remove&workspace=client-a"); strings.Contains(page, fixtureCustomerDeletionDialogID) ||
		strings.Contains(page, fixtureCustomerDeletionTrigger) {
		t.Fatal("the workspace removal page offered account deletion")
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
	status, body, _ := managementNativeResponse(b, path+"?lang=da", form)
	if status != http.StatusServiceUnavailable || provider.effects != 1 ||
		journal.confirmed != (CustomerDeletionTarget{}) {
		t.Fatalf("provider removal without an independent confirmation appeared complete: %d", status)
	}
	if !strings.Contains(body, `href="/portal/operator/customer-accounts?lang=da&amp;view=pending-deletions"`) {
		t.Fatal("an unconfirmed deletion did not offer direct access to the pending deletions")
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

func checkCustomerAccountDeletionViews(t *testing.T, b *browserFixture, action, subject string) {
	t.Helper()
	const titleID = "customer-account-delete-title"
	const cancelMarker = "data-customer-account-delete-cancel"
	for _, locale := range []struct{ lang, title, typedLabel, cancel, retention string }{
		{"en", "Delete customer account", "Type DELETE to confirm", "Cancel", "Invoices and other records that must be kept are retained."},
		{"da", "Slet kundens konto", "Skriv DELETE for at bekræfte", "Annuller", "alle åbne invitationer fjernes"},
	} {
		detail := customerAccountsPath + "?" + url.Values{"lang": {locale.lang}, "account": {subject}}.Encode()
		fallback := detail + "&view=delete-account"
		page := mustPage(t, b, detail)
		doc, err := html.Parse(strings.NewReader(page))
		if err != nil {
			t.Fatal(err)
		}
		trigger := requiredDeletionElement(t, doc, fixtureCustomerDeletionTrigger, "")
		if trigger.Data != "a" || linkAttribute(trigger, "href") != fallback || maintenanceText(trigger) != locale.title {
			t.Fatalf("%s account detail needs a named deletion link to the standalone confirmation", locale.lang)
		}
		dialog := requiredDeletionElement(t, doc, "id", fixtureCustomerDeletionDialogID)
		if dialog.Data != "dialog" || serviceQuoteHasAttr(dialog, "open") || linkAttribute(dialog, "aria-labelledby") != titleID ||
			!strings.Contains(maintenanceText(dialog), "fixture@example.test") {
			t.Fatalf("%s account detail needs a closed, named dialog containing the selected sign-in", locale.lang)
		}
		if title := requiredDeletionElement(t, dialog, "id", titleID); maintenanceText(title) != locale.title {
			t.Fatalf("%s account deletion dialog title is missing its localized name", locale.lang)
		}
		cancel := requiredDeletionElement(t, dialog, cancelMarker, "")
		if cancel.Data != "button" || linkAttribute(cancel, "type") != "button" || maintenanceText(cancel) != locale.cancel {
			t.Fatalf("%s account deletion dialog needs a named cancel control that cannot submit the form", locale.lang)
		}
		localizedAction := action + "?lang=" + locale.lang
		checkCustomerAccountDeletionForm(t, dialog, localizedAction, subject, locale.title, locale.typedLabel)

		page = mustPage(t, b, fallback)
		if strings.Contains(page, fixtureCustomerDeletionDialogID) || strings.Contains(page, fixtureCustomerDeletionTrigger) ||
			!strings.Contains(page, "Fixture Customer") || !strings.Contains(page, locale.retention) {
			t.Fatalf("%s account deletion needs a standalone confirmation with the selected account and retention explanation", locale.lang)
		}
		doc, err = html.Parse(strings.NewReader(page))
		if err != nil {
			t.Fatal(err)
		}
		form := checkCustomerAccountDeletionForm(t, doc, localizedAction, subject, locale.title, locale.typedLabel)
		cancel = requiredDeletionElement(t, form, "href", detail)
		if cancel.Data != "a" || maintenanceText(cancel) != locale.cancel {
			t.Fatalf("%s standalone account deletion needs a native cancel link back to the detail page", locale.lang)
		}
		if submit := requiredDeletionElement(t, form, "type", "submit"); serviceQuoteHasAttr(submit, "disabled") {
			t.Fatalf("%s standalone account deletion needs a native submit button", locale.lang)
		}
	}
}

func checkCustomerAccountDeletionForm(t *testing.T, container *html.Node, action, subject, title, typedLabel string) *html.Node {
	t.Helper()
	form := requiredDeletionElement(t, container, "action", action)
	if form.Data != "form" || linkAttribute(form, "method") != "post" {
		t.Fatalf("account deletion must POST to %s", action)
	}
	csrf := requiredDeletionElement(t, form, "name", "csrf_token")
	selected := requiredDeletionElement(t, form, "name", "subject")
	if csrf.Data != "input" || linkAttribute(csrf, "type") != "hidden" || linkAttribute(csrf, "value") == "" ||
		selected.Data != "input" || linkAttribute(selected, "type") != "hidden" || linkAttribute(selected, "value") != subject {
		t.Fatalf("account deletion form at %s needs the CSRF token and selected subject", action)
	}
	confirm := requiredDeletionElement(t, form, "name", "confirm")
	label := requiredDeletionElement(t, form, "for", "confirm-account-deletion")
	if confirm.Data != "input" || linkAttribute(confirm, "id") != "confirm-account-deletion" ||
		linkAttribute(confirm, "type") != "text" || linkAttribute(confirm, "data-match") != "DELETE" ||
		!serviceQuoteHasAttr(confirm, "required") || linkAttribute(confirm, "maxlength") != "6" ||
		linkAttribute(confirm, "autocomplete") != "off" || linkAttribute(confirm, "value") != "" ||
		label.Data != "label" || maintenanceText(label) != typedLabel {
		t.Fatalf("account deletion form at %s needs a blank, labeled field that requires typing DELETE", action)
	}
	submit := requiredDeletionElement(t, form, "type", "submit")
	if submit.Data != "button" || !slices.Contains(strings.Fields(linkAttribute(submit, "class")), "operator-danger-button") ||
		maintenanceText(submit) != title {
		t.Fatalf("account deletion form at %s needs a named danger button", action)
	}
	return form
}

func requiredDeletionElement(t *testing.T, container *html.Node, key, value string) *html.Node {
	t.Helper()
	var found *html.Node
	for node := range container.Descendants() {
		if slices.Contains(node.Attr, html.Attribute{Key: key, Val: value}) {
			if found != nil {
				t.Fatalf("account deletion markup repeats %s=%q", key, value)
			}
			found = node
		}
	}
	if found == nil {
		t.Fatalf("account deletion markup is missing %s=%q", key, value)
	}
	return found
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

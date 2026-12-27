package identity

// cspell:words retur tilbud registrer

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

const returnedEmailWorkspace = customerWorkspacePath + "?lang=en&workspace=private-client-key"

// returnedEmailFixture signs an operator in. Two customers have saved an address.
func returnedEmailFixture(t *testing.T) (*browserFixture, Principal) {
	t.Helper()
	b := newBrowserFixture(t)
	acceptanceFlags(t, b, true, true, true, true, true, true)
	customer := enroll(t, b.svc, b.f, "returned-client", "private-client-key", "client")
	enroll(t, b.svc, b.f, "other-client", "other-client-key", "client")
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_contacts(client_id,name,email,revision) VALUES
 ('private-client-key','Fictional Customer','old@example.invalid',1),
 ('other-client-key','Other Customer','other@example.invalid',1)`)
	triageSignIn(t, b, "returned-operator", "operator-workspace", "operator")
	return b, customer
}

func returnedEmailRows(t *testing.T, b *browserFixture) []string {
	t.Helper()
	emails, err := b.svc.returnedEmails(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	rows := make([]string, 0, len(emails))
	for _, email := range emails {
		rows = append(rows, email.Workspace+" "+email.Kind+" "+email.Day())
	}
	slices.Sort(rows)
	return rows
}

func returnedEmailForm(b *browserFixture, kind, day string) url.Values {
	return url.Values{"csrf_token": {b.csrf(returnedEmailWorkspace)}, "workspace": {"private-client-key"}, "kind": {kind}, "day": {day}}
}

func sendReturnedEmailForm(t *testing.T, b *browserFixture, path string, form url.Values, want int) {
	t.Helper()
	status, headers := managementNativeRequest(b, path+"?lang=en&focus=workspace", form)
	if status != want || want == http.StatusSeeOther && headers.Get("Location") != returnedEmailWorkspace {
		t.Fatalf("%s returned %d to %q, want %d", path, status, headers.Get("Location"), want)
	}
}

func TestTheOperatorRecordsAReturnedEmailUntilItIsHandled(t *testing.T) {
	b, _ := returnedEmailFixture(t)
	expectText(t, mustPage(t, b, returnedEmailWorkspace), "Returned emails", "old@example.invalid", "Order confirmation")
	if strings.Contains(operatorInbox(t, b, "en"), "Returned emails") {
		t.Fatal("the request list mentions returned emails before there is one")
	}
	form := returnedEmailForm(b, "offer", "2026-01-15")
	for range 2 {
		sendReturnedEmailForm(t, b, recordReturnedEmailPath, form, http.StatusSeeOther)
	}
	want := []string{"private-client-key offer 2026-01-15"}
	if rows := returnedEmailRows(t, b); !slices.Equal(rows, want) {
		t.Fatalf("recording it twice left %q, want %q", rows, want)
	}
	handled := `action="/portal/operator/customers/returned-email/handled`
	expectText(t, mustPage(t, b, returnedEmailWorkspace), handled, "2026-01-15")
	expectText(t, operatorInbox(t, b, "en"), "Returned emails", "Offer, <time", "workspace=private-client-key#returned-emails")
	expectText(t, operatorInbox(t, b, "da"), "E-mails, der kom retur", "Tilbud, <time")
	fixtureExec(t, migrationDB(t), `UPDATE portal_contacts SET invoice_email='invoices@example.invalid' WHERE client_id='private-client-key'`)
	expectText(t, mustPage(t, b, returnedEmailWorkspace), "or an invoice to <strong>invoices@example.invalid</strong> come back?")
	other := strings.Replace(returnedEmailWorkspace, "private-client-key", "other-client-key", 1)
	if page := mustPage(t, b, other); strings.Contains(page, handled) || !strings.Contains(page, "other@example.invalid") {
		t.Fatal("another customer's page shows the returned email")
	}
	for range 2 {
		sendReturnedEmailForm(t, b, handleReturnedEmailPath, form, http.StatusSeeOther)
	}
	if rows := returnedEmailRows(t, b); len(rows) != 0 {
		t.Fatalf("handling it left %q", rows)
	}
	if strings.Contains(operatorInbox(t, b, "en"), "Returned emails") {
		t.Fatal("the request list still shows a handled email")
	}
	expectText(t, mustPage(t, b, "/portal/operator/audit?lang=en"), "Record returned email", "Mark returned email as handled")
	expectText(t, mustPage(t, b, "/portal/operator/audit?lang=da"), "Registrer e-mail, der kom retur")
}

func TestAReturnedEmailNeedsAKnownCustomerKindAndDay(t *testing.T) {
	b, _ := returnedEmailFixture(t)
	tomorrow := time.Now().In(copenhagen).AddDate(0, 0, 1).Format(time.DateOnly)
	for _, change := range [][2]string{
		{"workspace", "unknown-client-key"}, {"workspace", "operator-workspace"}, {"kind", "newsletter"},
		{"day", tomorrow}, {"day", "15-01-2026"}, {"day", ""}, {"address", "private@example.invalid"},
	} {
		form := returnedEmailForm(b, "offer", "2026-01-15")
		form.Set(change[0], change[1])
		sendReturnedEmailForm(t, b, recordReturnedEmailPath, form, http.StatusBadRequest)
	}
	form := returnedEmailForm(b, "offer", "2026-01-15")
	form.Del("csrf_token")
	sendReturnedEmailForm(t, b, recordReturnedEmailPath, form, http.StatusForbidden)
	b.signOut()
	b.as("returned-client")
	b.finish(b.start())
	form.Set("csrf_token", b.csrf("/portal/"))
	for _, path := range []string{recordReturnedEmailPath, handleReturnedEmailPath} {
		if status, _ := managementNativeRequest(b, path+"?lang=en", form); status != http.StatusForbidden {
			t.Fatalf("a customer reached %s: %d", path, status)
		}
	}
	if rows := returnedEmailRows(t, b); len(rows) != 0 {
		t.Fatalf("a refused form was saved: %q", rows)
	}
}

func TestANewAddressSettlesReturnedEmails(t *testing.T) {
	b, customer := returnedEmailFixture(t)
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_returned_emails(client_id,kind,returned_on) VALUES
 ('private-client-key','offer','2026-01-15'),('private-client-key','invoice','2026-01-16'),('other-client-key','offer','2026-01-15')`)
	offer, invoice, other := "private-client-key offer 2026-01-15", "private-client-key invoice 2026-01-16", "other-client-key offer 2026-01-15"
	contact := contactData{Name: "Fictional Customer", Email: "old@example.invalid"}
	for revision, step := range []struct {
		change func()
		want   []string
	}{
		{func() { contact.Name = "Renamed Customer" }, []string{other, invoice, offer}},
		// Invoices get their own, unchanged address first, so only the offer's address is corrected.
		{func() {
			contact.InvoiceGiven, contact.InvoiceEmail, contact.Email = true, "old@example.invalid", "new@example.invalid"
		}, []string{other, invoice}},
		{func() { contact.InvoiceEmail = "" }, []string{other}},
	} {
		step.change()
		contact.Revision = int64(revision + 1)
		if err := b.svc.saveContact(t.Context(), customer, contact); err != nil {
			t.Fatal(err)
		}
		if rows := returnedEmailRows(t, b); !slices.Equal(rows, step.want) {
			t.Fatalf("after change %d: %q, want %q", revision+1, rows, step.want)
		}
	}
	fixtureExec(t, owner, `DELETE FROM portal_contacts WHERE client_id='other-client-key'`)
	if rows := returnedEmailRows(t, b); len(rows) != 0 {
		t.Fatalf("a deleted contact kept %q", rows)
	}
}

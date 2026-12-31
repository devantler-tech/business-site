package identity

// cspell:words genåbnet slettet

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const completedCompanyOrder = `UPDATE portal_orders SET company_test_checkout=true`

// One click closes the company's own test order. It ends the hosting too, and nobody gets an email.
func TestRetentionProjectCloseEndsTestOrder(t *testing.T) {
	b := internalOrderFixture(t, operatorWorkspace)
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_internal_funding_workspaces(workspace_id) VALUES('devantler-tech')`)
	placePaceOrder(t, b, "internal")
	triageSignIn(t, b, "archivist", "operator-workspace", "operator")
	csrf := b.csrf(archiveProjectPage)
	expectText(t, changeArchive(t, b, csrf, "close", proposalRequestID), "Choose the last month")
	fixtureExec(t, owner, completedCompanyOrder)
	count := func() (sent int) {
		t.Helper()
		if err := owner.QueryRow(t.Context(), `SELECT count(*) FROM portal_mail_outbox`).Scan(&sent); err != nil {
			t.Fatal(err)
		}
		return sent
	}
	mails := count()
	expectText(t, mustPage(t, b, archiveProjectPage+"?lang=en"), "Closing it also ends its hosting and test subscription.")
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-internal-ordering"), []any{true, true, true, true, true, true, false})
	status, _, _ := b.request(http.MethodPost, archivePath, url.Values{"lang": {"en"}, "csrf_token": {csrf}, "project": {proposalRequestID}, "action": {"close"}}, b.site.URL)
	if status < http.StatusBadRequest {
		t.Fatal("a paused order changed", status)
	}
	assertCloseReason(t, b, "")
	internalOrderFlags(t, b, false)
	// Stripe's test mode is not connected here, which must not keep the project open.
	expectText(t, changeArchive(t, b, csrf, "close", proposalRequestID), "Project closed.", "did not confirm that the test subscription ended")
	var ends int
	if err := owner.QueryRow(t.Context(), `SELECT count(*) FROM portal_order_ends WHERE source='operator' AND operator_subject='archivist' AND last_month=$1`,
		billingMonth("card", time.Now())).Scan(&ends); err != nil || ends != 1 || count() != mails {
		t.Fatalf("test order has %d ends and %d new emails: %v", ends, count()-mails, err)
	}
	p := deletionActor(t, owner)
	fixtureExec(t, owner, `INSERT INTO portal_hosted_domains(request_id,client_id,domain)
 SELECT id,client_id,'fixture.invalid' FROM portal_requests WHERE project_order_id IS NULL`)
	deletionState(t, p, b.pool, "eligible")
}

// The operator types the name, and returns to the page they came from.
func TestConsentProjectDeletionDialog(t *testing.T) {
	b := newBrowserFixture(t)
	b.svc.customerDeletionJournal = &testProjectJournal{}
	form := reviewedDeletion(t, b, proposalRequestID)
	form.Set("inbox_search", "orchard")
	for _, name := range []string{"", "Private", "delete 1 projects"} {
		form.Set("name", name)
		status, _, header := b.request(http.MethodPost, deleteProjectPath, form, b.site.URL)
		if status != http.StatusSeeOther {
			t.Fatal("a different name", status)
		}
		expectText(t, mustPage(t, b, header.Get("Location")), "The text did not match. Nothing was deleted.", "data-delete-dialog", `value="orchard"`)
	}
	form.Set("name", " private  ORCHARD ")
	status, _, header := b.request(http.MethodPost, deleteProjectPath, form, b.site.URL)
	want := "/portal/operator/requests?lang=en&q=orchard&state=closed&done=deleted&count=1"
	if status != http.StatusSeeOther || header.Get("Location") != want {
		t.Fatalf("deletion %d to %q, want %q", status, header.Get("Location"), want)
	}
	expectText(t, mustPage(t, b, want), "Project deleted.")
}

// A search also finds closed projects. Their deletion asks on that same list.
func TestOperatorInboxSearchAsksBeforeDeletion(t *testing.T) {
	b := newBrowserFixture(t)
	b.svc.customerDeletionJournal = &testProjectJournal{}
	reviewedDeletion(t, b, proposalRequestID)
	const search = "/portal/operator/requests?lang=en&q=orchard"
	question := search + "&delete=" + proposalRequestID
	expectText(t, mustPage(t, b, search), strings.ReplaceAll(question, "&", "&amp;"))
	form := deletionForm(t, mustPage(t, b, question))
	form.Set("name", "Private orchard")
	status, _, header := b.request(http.MethodPost, deleteProjectPath, form, b.site.URL)
	if want := search + "&done=deleted&count=1"; status != http.StatusSeeOther || header.Get("Location") != want {
		t.Fatalf("deletion %d to %q, want %q", status, header.Get("Location"), want)
	}
}

// Closing, reopening and deleting on the project's own page return to that page while it exists.
func TestOperatorInboxActionsReturnToThePage(t *testing.T) {
	b := newBrowserFixture(t)
	b.svc.customerDeletionJournal = &testProjectJournal{}
	triageFlags(t, b, true, true, true)
	triageSignIn(t, b, "archivist", "operator-workspace", "operator")
	seedTriageRequest(t, b, proposalRequestID, "Private orchard", time.Now())
	page := archiveProjectPage + "?lang=da"
	act := func(path, form, want string) string {
		t.Helper()
		status, _, header := b.request(http.MethodPost, path, mustForm(t, b, page, form), b.site.URL)
		if status != http.StatusSeeOther || !strings.HasPrefix(header.Get("Location"), want) {
			t.Fatalf("%s returned %d to %q", form, status, header.Get("Location"))
		}
		return mustPage(t, b, header.Get("Location"))
	}
	expectText(t, act(archivePath, "close", archiveProjectPage+"?lang=da&done=closed"), "Projektet er lukket.", "Slet projekt")
	expectText(t, act(archivePath, "reopen", archiveProjectPage+"?lang=da&done=reopened"), "Projektet er genåbnet.")
	act(archivePath, "close", archiveProjectPage)
	page += "&delete=" + proposalRequestID
	expectText(t, act(deleteProjectPath, "delete", "/portal/operator/requests?lang=da&state=closed&done=deleted"), "Projektet er slettet.")
	for _, changed := range []url.Values{{"view": {"project"}, "project": {proposalRequestID, otherFixtureRequest}}, {"inbox_offer": {"unknown"}}} {
		changed.Set("lang", "en")
		changed.Set("action", "close")
		changed.Set("csrf_token", b.csrf("/portal/operator/requests"))
		if len(changed["project"]) == 0 {
			seedTriageRequest(t, b, proposalRequestID, "Private orchard", time.Now())
			changed.Set("project", proposalRequestID)
		}
		if status, _, _ := b.request(http.MethodPost, archivePath, changed, b.site.URL); status != http.StatusBadRequest {
			t.Fatal("unknown place to return to", status)
		}
	}
}

func mustForm(t *testing.T, b *browserFixture, page, action string) url.Values {
	t.Helper()
	body := mustPage(t, b, page)
	if action == "delete" {
		return deletionForm(t, body)
	}
	form := workNativeForm(t, body, "requests/archive")
	form.Set("action", action)
	return form
}

// The question belongs to a closed project and to the operator, whatever the address says.
func TestRetentionProjectDeletionDialogIsTheOperators(t *testing.T) {
	b := newBrowserFixture(t)
	reviewedDeletion(t, b, proposalRequestID)
	question := "&delete=" + proposalRequestID
	if page := mustPage(t, b, "/portal/operator/requests?lang=en"+question); strings.Contains(page, "data-delete-dialog") {
		t.Fatal("the active list asks about a deletion")
	}
	triageSignIn(t, b, "fictional-customer", "private-client-key", "client")
	if status, page, _ := b.request(http.MethodGet, "/portal/operator/requests?lang=en&state=closed"+question, nil, ""); status == http.StatusOK || strings.Contains(page, "Private orchard") {
		t.Fatal("a customer reads the question", status)
	}
}

// Work the customer paid for has to be finished. Nobody waits for the rest.
func TestRetentionProjectCloseWithoutPaymentNeedsNoFinishedWork(t *testing.T) {
	b, _ := paidCollection(t)
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_order_ends(order_id,last_month,source)
 SELECT id,date_trunc('month',now())-interval '1 month','stripe' FROM portal_orders`)
	assertCloseReason(t, b, "work")
	trial(t, owner, func(tx pgx.Tx) {
		fixtureExec(t, tx, `DELETE FROM portal_order_charges; UPDATE portal_orders SET one_time_minor=0`)
		var reason string
		if err := tx.QueryRow(t.Context(), "SELECT public.portal_project_close_reason($1)", proposalRequestID).Scan(&reason); err != nil || reason != "" {
			t.Fatalf("unpaid work holds the project: %q, %v", reason, err)
		}
	})
}

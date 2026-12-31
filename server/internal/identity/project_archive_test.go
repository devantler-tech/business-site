package identity

// cspell:words Genåbn

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const archivePath = "/portal/operator/requests/archive"
const archiveProjectPage = "/portal/operator/requests/" + proposalRequestID

func assertCloseReason(t *testing.T, b *browserFixture, want string) {
	t.Helper()
	var got string
	if err := b.pool.QueryRow(t.Context(), "SELECT public.portal_project_close_reason($1)", proposalRequestID).Scan(&got); err != nil || got != want {
		t.Fatalf("what keeps the project open: got %q, want %q: %v", got, want, err)
	}
}

func changeArchive(t *testing.T, b *browserFixture, token, action string, ids ...string) string {
	t.Helper()
	v := url.Values{"lang": {"en"}, "csrf_token": {token}, "project": ids, "action": {action}}
	status, body, header := b.request(http.MethodPost, archivePath, v, b.site.URL)
	if status == http.StatusSeeOther {
		return mustPage(t, b, header.Get("Location"))
	}
	if status != http.StatusOK {
		t.Fatalf("project action %d", status)
	}
	return body
}

func TestRetentionProjectCloseKeepsCollection(t *testing.T) {
	b, _ := paidCollection(t)
	customer := b.client
	operator := triageSignIn(t, b, "archivist", "operator-workspace", "operator")
	owner := migrationDB(t)
	token := b.csrf(archiveProjectPage)
	closeProject := func(want string) {
		t.Helper()
		if got := changeArchive(t, b, token, "close", proposalRequestID); !strings.Contains(got, want) {
			t.Fatalf("missing %s", want)
		}
	}
	closeProject("Choose the last month")
	fixtureExec(t, owner, `INSERT INTO portal_order_ends(order_id,last_month,source)
 SELECT id,date_trunc('month',now())-interval '1 month','stripe' FROM portal_orders`)
	closeProject("Finish the work")
	fixtureExec(t, owner, `INSERT INTO portal_order_completions(order_id,operator_issuer,operator_subject)
 SELECT id,'fixture','operator' FROM portal_orders`)
	changeFixtureFunding(t, "unsettled")
	closeProject("Check the open payment")
	fixtureExec(t, owner, "UPDATE portal_order_charges SET state='settled',settled_at=clock_timestamp()")
	if body := mustPage(t, b, archiveProjectPage+"?lang=en"); !strings.Contains(body, "No email will be sent.") || !strings.Contains(body, "Hosting ends on") {
		t.Fatal("missing notice")
	}
	b.client = customer
	if !strings.Contains(mustPage(t, b, codeCustomerPath+"?lang=en"), codeOffer) {
		t.Fatal("missing initial collection")
	}
	b.client = operator
	closeProject("Project closed.")
	var kept bool
	if err := owner.QueryRow(t.Context(), `SELECT NOT EXISTS(SELECT 1 FROM portal_request_closures)
 AND (SELECT count(*)=1 FROM portal_order_ends) AND (SELECT count(*)=1 FROM portal_order_completions)
 AND EXISTS (SELECT 1 FROM portal_operator_audit WHERE action='projects.close' AND target=$1)`, proposalRequestID).Scan(&kept); err != nil || !kept {
		t.Fatal("altered service records or missing log", err)
	}
	b.client = customer
	body := mustPage(t, b, codeCustomerPath+"?lang=en")
	if !strings.Contains(body, "This project is closed.") || !strings.Contains(body, codeOffer) {
		t.Fatal("closing hid the receipt or shortened collection")
	}
	if status, _, _ := requestCode(t, b, b.csrf(codeTokenPath)); status != http.StatusOK {
		t.Fatal("could not collect", status)
	}
	b.client = operator
	if !strings.Contains(changeArchive(t, b, token, "reopen", proposalRequestID), "Project reopened.") {
		t.Fatal("reopening")
	}
}

func TestRetentionProjectNeverReopensCancellation(t *testing.T) {
	b := cancellationFixture(t)
	b.cancel(t, cancellationForm(t, cancellationPage(t, b, "en")), http.StatusSeeOther)
	triageSignIn(t, b, "archive-reader", "operator-workspace", "operator")
	token := b.csrf("/portal/operator/requests")
	if !strings.Contains(changeArchive(t, b, token, "reopen", proposalRequestID), "The customer cancelled") {
		t.Fatal("did not preserve customer decision")
	}
	wantCancellations(t, 1)
}

func TestRetentionProjectMixedResultsAndAuthority(t *testing.T) {
	b := billingFixture(t)
	fundFixtureOrder(t)
	seedTriageRequest(t, b, otherFixtureRequest, "Fictional theatre", time.Now())
	csrf := b.csrf("/portal/requests/" + proposalRequestID)
	v := url.Values{"lang": {"en"}, "csrf_token": {csrf}, "project": {otherFixtureRequest}, "action": {"close"}}
	if code, _, _ := b.request(http.MethodPost, archivePath, v, b.site.URL); code != http.StatusForbidden {
		t.Fatal("customer", code)
	}
	machine := linkFixtureAgent(t, b, nil)
	if code, _, _ := agentRequest(t, b, b.site.Client(), http.MethodPost, archivePath, fixtureAgentToken(t, b, machine)); code != 401 && code != 403 {
		t.Fatal("agent", code)
	}
	triageSignIn(t, b, "project-keeper", "operator-workspace", "operator")
	token := b.csrf(archiveProjectPage)
	result := changeArchive(t, b, token, "close", otherFixtureRequest, proposalRequestID)
	for _, want := range []string{"Fictional theatre", "Project closed.", "Choose the last month"} {
		if !strings.Contains(result, want) {
			t.Fatalf("no result for %q", want)
		}
	}
	if !strings.Contains(mustPage(t, b, "/portal/operator/requests/"+otherFixtureRequest+"?lang=da"), "Genåbn projekt") {
		t.Fatal("missing Danish reopening")
	}
	if !strings.Contains(changeArchive(t, b, token, "reopen", otherFixtureRequest), "Project reopened.") {
		t.Fatal("could not undo close")
	}
	if !strings.Contains(mustPage(t, b, "/portal/operator/requests/"+otherFixtureRequest+"?lang=en"), "Close project") {
		t.Fatal("still closed")
	}
	var ok bool
	if err := b.pool.QueryRow(t.Context(), `SELECT NOT EXISTS(SELECT 1 FROM portal_project_archives) AND NOT EXISTS(SELECT 1 FROM portal_request_closures)
 AND NOT has_table_privilege(current_user,'portal_project_archives','DELETE,UPDATE,INSERT')
 AND NOT has_table_privilege(current_user,'portal_requests','DELETE')`).Scan(&ok); err != nil || !ok {
		t.Fatal("unprotected or retained closure", err)
	}
}

func TestRetentionProjectCloseAgainstOrder(t *testing.T) {
	for _, closeFirst := range []bool{false, true} {
		b := billingFixture(t)
		customer := enroll(t, b.svc, b.f, "fictional-buyer", "private-client-key", "client")
		op := enroll(t, b.svc, b.f, "fictional-closer", "operator-workspace", "operator")
		form, _ := orderFormFields(t, b, "en")
		ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
		owner := migrationDB(t)
		closed, ordered := make(chan string, 1), make(chan error, 1)
		closeOne := func() {
			var result string
			err := b.pool.QueryRow(ctx, "SELECT public.portal_archive_project($1,$2,$3,$4,false)", proposalRequestID, op.issuer, op.subject, op.membershipIncarnation).Scan(&result)
			if err != nil {
				result = err.Error()
			}
			closed <- result
		}
		order := func() {
			_, err := b.svc.placeOrder(ctx, customer, proposalRequestID, form.Get("acceptance"), "invoice", true, false, false, nil, mailContext{Lang: "en", TermsHash: form.Get("terms_hash"), Portal: b.site.URL, TermsAccepted: true}, appointmentOrderSelection{})
			ordered <- err
		}
		first, second := order, closeOne
		if closeFirst {
			first, second = second, first
		}
		inOrder(ctx, t, owner, first, second)
		result, err := <-closed, <-ordered
		cancel()
		if closeFirst && (result != "closed" || err == nil) || !closeFirst && (err != nil || (result != "payment" && result != "hosting")) {
			t.Fatalf("close first %v got %s, %v", closeFirst, result, err)
		}
		trial(t, owner, func(tx pgx.Tx) {
			var safe bool
			if err := tx.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM portal_orders)<>EXISTS(SELECT 1 FROM portal_project_archives)`).Scan(&safe); err != nil || !safe {
				t.Fatal("expected one winner", err)
			}
		})
	}
}

// A quote sent before closing can't become an order afterwards, until the project is reopened.
func TestRetentionProjectCloseWithdrawsTheOffer(t *testing.T) {
	b, p, review := preparedConsentFixture(t, "closed-offer")
	owner := migrationDB(t)
	fixtureExec(t, owner, archiveListedProject, proposalRequestID)
	if _, err := b.svc.acceptProposalChecked(t.Context(), p, proposalRequestID, review.Key, nil); err == nil {
		t.Fatal("a closed project was accepted")
	}
	fixtureExec(t, owner, `DELETE FROM portal_project_archives`)
	if _, err := b.svc.acceptProposalChecked(t.Context(), p, proposalRequestID, review.Key, nil); err != nil {
		t.Fatal("a reopened project was refused", err)
	}
}

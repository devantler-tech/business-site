package identity

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestHostingNoticeStatementRequiresTheReviewedRecipientAndDecision(t *testing.T) {
	b, id, decision, approval := hostingStatementFixture(t)
	sender := mailFixture(t, b)
	approval.Set("notice_lang", "en")
	if status, _, _ := b.request(http.MethodPost, hostingNoticeStatementPath, approval, b.site.URL); status != http.StatusBadRequest {
		t.Fatalf("the language could change after preview: %d", status)
	}
	approval.Set("notice_lang", "da")
	for range 2 {
		if status, _, _ := b.request(http.MethodPost, hostingNoticeStatementPath, approval, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("case approval or identical retry returned %d", status)
		}
	}
	var language, body string
	var revision int64
	var exactAddress bool
	if err := b.pool.QueryRow(t.Context(), `SELECT locale,body,contact_revision,recipient_sha256=$2 FROM portal_hosting_notice_statements
 WHERE report_id=$1 AND revision=1 AND state='pending'`, id, digest("client@example.invalid")).Scan(&language, &body, &revision, &exactAddress); err != nil ||
		language != "da" || !strings.Contains(body, decision.Get("measure")) || revision != 1 || !exactAddress {
		t.Fatal("the queued statement was not bound to the reviewed decision, address and language", err)
	}
	fixtureExec(t, migrationDB(t), `UPDATE portal_contacts SET email='replacement@example.invalid',revision=revision+1
 WHERE client_id='private-client-key'`)
	if status, _, _ := b.request(http.MethodPost, hostingNoticeStatementPath, approval, b.site.URL); status != http.StatusBadRequest {
		t.Fatalf("the address could change after preview: %d", status)
	}
	if err := b.svc.SendQueuedMail(t.Context()); err != nil || len(sender.messages()) != 1 {
		t.Fatal("a changed contact sent a customer statement", err)
	}
	if page := mustPage(t, b, hostingNoticeInbox+"?report="+id); !strings.Contains(page, "Customer notice paused") {
		t.Fatal("the operator cannot see that the contact changed before delivery")
	}
}

func TestHostingNoticeStatementDeliveryUsesTheExactPreviewOnce(t *testing.T) {
	b, id, _, approval := hostingStatementFixture(t)
	sender := mailFixture(t, b)
	if status, _, _ := b.request(http.MethodPost, hostingNoticeStatementPath, approval, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("case approval returned %d", status)
	}
	sendFixtureMailTwice(t, b)
	messages := sender.messages()
	if len(messages) != 2 || messages[1].To != "client@example.invalid" || messages[1].To == messages[0].To {
		t.Fatal("the reporter receipt and reviewed statement did not go to their respective contacts exactly once")
	}
	var subject, body, state string
	if err := b.pool.QueryRow(t.Context(), `SELECT subject,body,state FROM portal_hosting_notice_statements WHERE report_id=$1`, id).
		Scan(&subject, &body, &state); err != nil || messages[1].Subject != subject || messages[1].Body != body || state != "sent" {
		t.Fatal("delivery did not preserve the approved message and record the result", err)
	}
	if page := mustPage(t, b, hostingNoticeInbox+"?report="+id); !strings.Contains(page, "Customer notice accepted by the mail server") {
		t.Fatal("the operator cannot see the recorded mail-server acceptance")
	}
}

// The fixed contact line may match the address a report was filed with. The
// reporter's address anywhere else in the statement still stops it.
func TestHostingNoticeStatementAllowsItsOwnContactLine(t *testing.T) {
	b, id, decision, approval := hostingStatementFixture(t)
	owner := migrationDB(t)
	for _, trial := range []struct {
		reporter string
		status   int
	}{{decision.Get("measure"), http.StatusBadRequest}, {"NED@devantler.tech", http.StatusSeeOther}} {
		fixtureExec(t, owner, `UPDATE portal_issue_reports SET reporter_email=$2 WHERE id=$1`, id, trial.reporter)
		if status, _, _ := b.request(http.MethodPost, hostingNoticeStatementPath, approval, b.site.URL); status != trial.status {
			t.Errorf("a report from %q returned %d, want %d", trial.reporter, status, trial.status)
		}
	}
}

func TestHostingNoticeStatementRetriesDefiniteTimeout(t *testing.T) {
	b, id, _, approval := hostingStatementFixture(t)
	if status, _, _ := b.request(http.MethodPost, hostingNoticeStatementPath, approval, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("case approval returned %d", status)
	}
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	timeout := mailerFunc(func(_ context.Context, message mail.Message) error {
		if !strings.HasPrefix(message.ID, "hosting-statement-") {
			return nil
		}
		// Expire the attempt before SMTP submits the statement.
		cancel(context.DeadlineExceeded)
		return context.Cause(ctx)
	})
	if err := b.svc.EnableMail(timeout); err != nil {
		t.Fatal(err)
	}
	deliveryErr := b.svc.SendQueuedMail(ctx)
	const readState = `SELECT state,attempt_count FROM portal_hosting_notice_statements WHERE report_id=$1`
	var state string
	var attempts int
	if err := b.pool.QueryRow(t.Context(), readState, id).Scan(&state, &attempts); err != nil || state != "pending" || attempts != 1 {
		t.Fatalf("the known non-delivery was not recorded for retry: state=%q attempts=%d error=%v", state, attempts, err)
	}
	if !errors.Is(deliveryErr, context.DeadlineExceeded) {
		t.Fatalf("the dispatcher did not report the delivery timeout: %v", deliveryErr)
	}
	sender := mailFixture(t, b)
	sendFixtureMailTwice(t, b)
	messages := sender.messages()
	if len(messages) != 1 || messages[0].ID != "hosting-statement-"+id+"-1" {
		t.Fatal("the dispatcher did not retry the same statement exactly once")
	}
	if err := b.pool.QueryRow(t.Context(), readState, id).Scan(&state, &attempts); err != nil || state != "sent" || attempts != 2 {
		t.Fatalf("the successful retry was not recorded: state=%q attempts=%d error=%v", state, attempts, err)
	}
}

func TestHostingNoticeStatementHoldsAnUnconfirmedDelivery(t *testing.T) {
	b, id, _, approval := hostingStatementFixture(t)
	receiver := enableUnconfirmedHostingMail(t, b)
	if status, _, _ := b.request(http.MethodPost, hostingNoticeStatementPath, approval, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("case approval returned %d", status)
	}
	if err := b.svc.SendQueuedMail(t.Context()); !errors.Is(err, mail.ErrDeliveryUnconfirmed) {
		t.Fatal("an uncertain SMTP response did not leave the statement unconfirmed", err)
	}
	sendFixtureMailTwice(t, b)
	messages := receiver.Messages()
	if len(messages) != 2 || !strings.Contains(messages[1].Data, "Message-ID: <hosting-statement-"+id+"-1@devantler.tech>") {
		t.Fatal("the customer statement was resubmitted or lost its message identifier")
	}
	if page := mustPage(t, b, hostingNoticeInbox+"?report="+id); !strings.Contains(page, "Check delivery of the customer notice") {
		t.Fatal("the operator cannot see that the message needs follow-up")
	}
}

func hostingStatementFixture(t *testing.T) (*browserFixture, string, url.Values, url.Values) {
	t.Helper()
	b := acceptedServiceQuoteFixture(t, proposalServiceSoftware)
	id := submitDecisionNotice(t, b)
	b.signOut()
	b.as("proposal-operator")
	b.finish(b.start())
	inbox := hostingNoticeInbox + "?report=" + id
	decision := saveHostingFixtureRestriction(t, b, id)
	seedHostingNoticeCustomer(t)
	preview := url.Values{"csrf_token": {b.csrf(inbox)}, "lang": {"en"}, "notice_lang": {"da"}, "report": {id}, "workspace": {"Fictional Bakery"}}
	status, page, _ := b.request(http.MethodPost, hostingNoticeRecipientPath, preview, b.site.URL)
	fingerprint := regexp.MustCompile(`name="fingerprint" value="([a-f0-9]{64})"`).FindStringSubmatch(page)
	if status != http.StatusOK || len(fingerprint) != 2 {
		t.Fatalf("the customer statement had no approval form: %d", status)
	}
	approval := url.Values{"csrf_token": {b.csrf(inbox)}, "report": {id}, "revision": {"1"}, "workspace": {"private-client-key"}, "notice_lang": {"da"}, "fingerprint": {fingerprint[1]}}
	return b, id, decision, approval
}

func TestHostingNoticeStatementMigrationPreservesTheExistingReporterDelivery(t *testing.T) {
	b := newBrowserFixture(t)
	id := submitDecisionNotice(t, b)
	triageSignIn(t, b, "fixture-statement-operator", "operator-workspace", "operator")
	inbox := hostingNoticeInbox + "?report=" + id
	saveHostingFixtureRestriction(t, b, id)
	approval := url.Values{"csrf_token": {b.csrf(inbox)}, "lang": {"en"}, "report": {id}, "revision": {"1"}}
	if status, _, _ := b.request(http.MethodPost, hostingNoticeOutcomePath, approval, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("queueing the reporter's outcome returned %d", status)
	}
	ctx := t.Context()
	owner := migrationDB(t)
	rewindHostingNoticeStatementsFixture(t, owner)
	if err := CheckSchemaCurrent(ctx, b.pool); err == nil {
		t.Fatal("runtime accepted the old schema before creating the customer queue")
	}
	if err := MigrateWithRuntimeRole(ctx, owner, "portal_runtime"); err != nil {
		t.Fatal(err)
	}
	if err := CheckRuntimeRole(ctx, b.pool); err != nil {
		t.Fatal(err)
	}
	var existing, statements int
	if err := b.pool.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM portal_hosting_notice_outcomes WHERE report_id=$1 AND revision=1 AND state='pending'),
 (SELECT count(*) FROM portal_hosting_notice_statements)`, id).Scan(&existing, &statements); err != nil || existing != 1 || statements != 0 {
		t.Fatalf("earlier outcome count %d, customer statement count %d, error %v", existing, statements, err)
	}
	const appendStatement = `INSERT INTO portal_hosting_notice_statements(report_id,revision,workspace_id,contact_revision,recipient_sha256,locale,subject,body)
 VALUES($1,$2,'fixture-workspace',1,decode(repeat('00',32),'hex'),'en','Fictional statement','Fictional message')`
	_, err := b.pool.Exec(ctx, appendStatement, id, 2)
	var constraint *pgconn.PgError
	if !errors.As(err, &constraint) || constraint.Code != "23503" {
		t.Fatal("an absent decision revision accepted a statement", err)
	}
	if _, err := b.pool.Exec(ctx, appendStatement, id, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := b.pool.Exec(ctx, `UPDATE portal_hosting_notice_statements SET body='Changed' WHERE report_id=$1`, id); err == nil {
		t.Fatal("the runtime could revise the approved statement")
	}
	purgeHostingFixtureCase(t, id)
	if err := b.pool.QueryRow(ctx, `SELECT count(*) FROM portal_hosting_notice_statements WHERE report_id=$1`, id).Scan(&statements); err != nil || statements != 0 {
		t.Fatalf("case purge left %d customer statements, error %v", statements, err)
	}
}

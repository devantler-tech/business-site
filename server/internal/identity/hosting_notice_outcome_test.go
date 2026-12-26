package identity

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
)

func TestHostingNoticeOutcomeRequiresOperatorApprovalAndSendsOnePrivateEmail(t *testing.T) {
	b := newBrowserFixture(t)
	sender := mailFixture(t, b)
	report := hostingReceiptForm(t, b, "da")
	submitHostingReceiptNotice(t, b, report)
	id := report.Get("submission_key")
	inbox := hostingNoticeInbox + "?report=" + id
	dispatch := hostingNoticeInbox + "/send-outcome"

	triageSignIn(t, b, "fixture-notice-customer", "fixture-notice-client", "client")
	form := url.Values{"csrf_token": {b.csrf(hostingNoticePath)}, "lang": {"en"}, "report": {id}, "revision": {"1"}}
	if status, _, _ := b.request(http.MethodPost, dispatch, form, b.site.URL); status != http.StatusForbidden {
		t.Fatalf("customer outcome request returned %d, want forbidden", status)
	}
	triageSignIn(t, b, "fixture-notice-operator", "operator-workspace", "operator")
	decision := saveHostingFixtureDecision(t, b, id)
	if err := b.svc.SendQueuedMail(t.Context()); err != nil || len(sender.messages()) != 1 {
		t.Fatal("saving the decision should leave only the original receipt to send")
	}
	form.Set("csrf_token", b.csrf(inbox))
	form.Set("revision", "2")
	if status, _, _ := b.request(http.MethodPost, dispatch, form, b.site.URL); status != http.StatusBadRequest {
		t.Fatalf("approval of a missing revision returned %d", status)
	}
	form.Set("revision", "1")
	form.Set("recipient", "different@example.invalid")
	if status, _, _ := b.request(http.MethodPost, dispatch, form, b.site.URL); status != http.StatusBadRequest {
		t.Fatalf("approval accepted an overridden recipient: %d", status)
	}
	form.Del("recipient")
	for range 2 {
		if status, _, _ := b.request(http.MethodPost, dispatch, form, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("operator approval or identical retry returned %d", status)
		}
	}
	sender.fail = true
	if err := b.svc.SendQueuedMail(t.Context()); err == nil {
		t.Fatal("a temporary failure should leave the outcome pending")
	}
	sender.fail = false
	sendFixtureMailTwice(t, b)
	messages := sender.messages()
	if len(messages) != 2 {
		t.Fatalf("wanted a receipt and one outcome, got %d messages", len(messages))
	}
	outcome := messages[1]
	if outcome.To != report.Get("reporter_email") || !strings.Contains(outcome.Subject, "indberetning") ||
		!strings.Contains(outcome.Body, decision.Get("redress")) || !strings.Contains(outcome.Body, id) {
		t.Fatal("the outcome did not preserve the reporter, language, redress and case reference")
	}
	for _, private := range []string{report.Get("location"), report.Get("reason"), report.Get("reporter_name"), decision.Get("facts")} {
		if strings.Contains(outcome.Subject, private) || strings.Contains(outcome.Body, private) {
			t.Fatal("the outcome disclosed private case material")
		}
	}
	if page := mustPage(t, b, inbox); !strings.Contains(page, "Outcome email sent") {
		t.Fatal("the case does not show the operator the delivery result")
	}
}

func TestHostingNoticeOutcomeHoldsLostSMTPReplyAndPurgesWithTheCase(t *testing.T) {
	b := newBrowserFixture(t)
	receiver := enableUnconfirmedHostingMail(t, b)
	id := submitDecisionNotice(t, b)
	inbox := hostingNoticeInbox + "?report=" + id
	dispatch := hostingNoticeInbox + "/send-outcome"
	triageSignIn(t, b, "fixture-notice-outcome-operator", "operator-workspace", "operator")
	saveHostingFixtureDecision(t, b, id)
	form := url.Values{"csrf_token": {b.csrf(inbox)}, "lang": {"en"}, "report": {id}, "revision": {"1"}}
	if status, _, _ := b.request(http.MethodPost, dispatch, form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("approval returned %d", status)
	}
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-hosting-notices"}, []any{true, false})
	if err := b.svc.SendQueuedMail(t.Context()); err != nil || len(receiver.Messages()) != 0 {
		t.Fatal("the disabled feature sent mail")
	}
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-hosting-notices"}, []any{true, true})
	if err := b.svc.SendQueuedMail(t.Context()); !errors.Is(err, mail.ErrDeliveryUnconfirmed) {
		t.Fatal("the dispatch did not hold the unconfirmed outcome email")
	}
	if err := b.svc.SendQueuedMail(t.Context()); err != nil || len(receiver.Messages()) != 2 {
		t.Fatal("the dispatcher should only submit the receipt and outcome once each")
	}
	if data := receiver.Messages()[1].Data; !strings.Contains(data, "Message-ID: <hosting-outcome-"+id+"-1@devantler.tech>") {
		t.Fatal("the outcome lacks a traceable, version-specific message ID")
	}
	if page := mustPage(t, b, inbox); !strings.Contains(page, "Check outcome email delivery") {
		t.Fatal("the operator cannot see that the outcome needs follow-up")
	}
	purgeHostingFixtureCase(t, id)
	var remaining int
	if err := migrationDB(t).QueryRow(t.Context(), `SELECT count(*) FROM portal_hosting_notice_outcomes WHERE report_id=$1`, id).
		Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("purging the case left %d outcome records: %v", remaining, err)
	}
}

func TestHostingNoticeOutcomeSkipsAnEarlierDecisionBeforeDispatch(t *testing.T) {
	b := newBrowserFixture(t)
	sender := mailFixture(t, b)
	report := hostingReceiptForm(t, b, "en")
	submitHostingReceiptNotice(t, b, report)
	id := report.Get("submission_key")
	inbox := hostingNoticeInbox + "?report=" + id
	triageSignIn(t, b, "fixture-notice-revision-operator", "operator-workspace", "operator")
	decision := saveHostingFixtureDecision(t, b, id)
	if err := b.svc.SendQueuedMail(t.Context()); err != nil || len(sender.messages()) != 1 {
		t.Fatal("the fixture must send only the original receipt before approval")
	}
	queue := url.Values{"csrf_token": {b.csrf(inbox)}, "lang": {"en"}, "report": {id}, "revision": {"1"}}
	if status, _, _ := b.request(http.MethodPost, hostingNoticeOutcomePath, queue, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("first outcome approval returned %d", status)
	}
	// Retain the previous outcome as if a dispatcher selected it before the
	// operator committed a higher revision.
	earlier := hostingNoticeOutcome{reportID: id, locale: "en", recipient: report.Get("reporter_email"),
		outcome: decision.Get("outcome"), redress: decision.Get("redress"), revision: 1}
	decision.Set("revision", "1")
	decision.Set("redress", "Request a review of the revised decision.")
	if status, _, _ := b.request(http.MethodPost, hostingNoticeInbox, decision, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("saving the newer revision returned %d", status)
	}
	connection, err := b.svc.pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	claimErr := b.svc.sendHostingNoticeOutcome(t.Context(), connection.Conn(), sender, earlier)
	connection.Release()
	if claimErr != nil || len(sender.messages()) != 1 {
		t.Fatal("a previously selected outcome for the superseded revision reached email delivery")
	}
	queue.Set("revision", "2")
	if status, _, _ := b.request(http.MethodPost, hostingNoticeOutcomePath, queue, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("revised outcome approval returned %d", status)
	}
	if err := b.svc.SendQueuedMail(t.Context()); err != nil {
		t.Fatal(err)
	}
	messages := sender.messages()
	if len(messages) != 2 || !strings.Contains(messages[1].Body, decision.Get("redress")) {
		t.Fatal("only the approved revised decision should be sent after the original receipt")
	}
	if page := mustPage(t, b, inbox); !strings.Contains(page, "Replaced before sending") ||
		!strings.Contains(page, "Outcome email sent") || strings.Contains(page, "Outcome email queued") {
		t.Fatal("the case must distinguish the superseded email from the one actually sent")
	}
}

func TestHostingNoticeOutcomeClaimSeesARevisionCommittedWhileWaiting(t *testing.T) {
	b := newBrowserFixture(t)
	id := submitDecisionNotice(t, b)
	inbox := hostingNoticeInbox + "?report=" + id
	triageSignIn(t, b, "fixture-notice-lock-operator", "operator-workspace", "operator")
	saveHostingFixtureDecision(t, b, id)
	queue := url.Values{"csrf_token": {b.csrf(inbox)}, "lang": {"en"}, "report": {id}, "revision": {"1"}}
	if status, _, _ := b.request(http.MethodPost, hostingNoticeOutcomePath, queue, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("outcome approval returned %d", status)
	}
	migrator := migrationDB(t)
	updating := beginFixtureTransaction(t.Context(), t, migrator)
	if err := lockHostingDecision(t.Context(), updating, id); err != nil {
		t.Fatal(err)
	}
	fixtureExec(t, updating, `INSERT INTO portal_hosting_notice_decisions(report_id,revision,outcome,facts,basis,measure,redress)
 VALUES($1,2,'no-restriction','New fictional facts','','','Contact us to request a review.')`, id)
	connection, err := b.svc.pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	pid := connection.Conn().PgConn().PID()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	type claimResult struct {
		claimed bool
		err     error
	}
	result := make(chan claimResult, 1)
	go func() {
		defer connection.Release()
		claimed, err := claimHostingNoticeOutcome(ctx, connection.Conn(), hostingNoticeOutcome{reportID: id, revision: 1})
		result <- claimResult{claimed: claimed, err: err}
	}()
	waitForFixtureDatabaseLock(ctx, t, migrator,
		`SELECT EXISTS(SELECT 1 FROM pg_locks WHERE locktype='advisory' AND pid=$1 AND NOT granted)`, pid)
	if err := updating.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case outcome := <-result:
		if outcome.err != nil || outcome.claimed {
			t.Fatalf("the claim failed to skip the superseded revision: %+v", outcome)
		}
	case <-ctx.Done():
		t.Fatal("the email claim did not finish after the decision committed")
	}
}

func saveHostingFixtureDecision(t *testing.T, b *browserFixture, id string) url.Values {
	t.Helper()
	form := hostingDecisionForm(b.csrf(hostingNoticeInbox+"?report="+id), id)
	if status, _, _ := b.request(http.MethodPost, hostingNoticeInbox, form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("saving a decision returned %d", status)
	}
	return form
}

// The reporter must read the decision that was made, in their own language.
//
// cspell:words besluttet begrænse indberettede klager
func TestHostingNoticeOutcomeMessageStatesTheDecision(t *testing.T) {
	for _, want := range []struct{ locale, outcome, subject, sentence, heading string }{
		{"en", "restriction", "Decision on your report", "We decided to impose a restriction on the reported content.", "How to challenge the decision"},
		{"en", "no-restriction", "Decision on your report", "We decided to impose no restriction on the reported content.", "How to challenge the decision"},
		{"da", "restriction", "Beslutning om din indberetning", "Vi har besluttet at begrænse det indberettede indhold.", "Sådan klager du over beslutningen"},
		{"da", "no-restriction", "Beslutning om din indberetning", "Vi har besluttet ikke at begrænse det indberettede indhold.", "Sådan klager du over beslutningen"},
	} {
		message := hostingNoticeOutcome{reportID: "case", revision: 2, locale: want.locale, recipient: "reporter@example.invalid",
			outcome: want.outcome, redress: "Write to us."}.message()
		if message.To != "reporter@example.invalid" || message.ID != "hosting-outcome-case-2" || message.Subject != want.subject ||
			!strings.HasPrefix(message.Body, want.sentence+"\n") || !strings.HasSuffix(message.Body, want.heading+"\nWrite to us.\n\n"+mailContact(want.locale)+"\n") {
			t.Errorf("the %s %s message reads %+v", want.locale, want.outcome, message)
		}
	}
}

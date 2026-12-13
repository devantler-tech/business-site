package identity

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/devantler-tech/business-site/server/internal/mail/fixture"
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
	decision := hostingDecisionForm(b.csrf(inbox), id)
	if status, _, _ := b.request(http.MethodPost, hostingNoticeInbox, decision, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("saving a decision returned %d", status)
	}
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
	for range 2 {
		if err := b.svc.SendQueuedMail(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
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
	receiver := fixture.Start(t, true, "")
	sender, err := mail.New(receiver.Addr, fixture.Username, fixture.Password, mail.DefaultFrom, receiver.Roots)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.svc.EnableMail(sender); err != nil {
		t.Fatal(err)
	}
	id := submitDecisionNotice(t, b)
	inbox := hostingNoticeInbox + "?report=" + id
	dispatch := hostingNoticeInbox + "/send-outcome"
	triageSignIn(t, b, "fixture-notice-outcome-operator", "operator-workspace", "operator")
	decision := hostingDecisionForm(b.csrf(inbox), id)
	if status, _, _ := b.request(http.MethodPost, hostingNoticeInbox, decision, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("saving a decision returned %d", status)
	}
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
	owner := migrationDB(t)
	fixtureExec(t, owner, `DELETE FROM portal_issue_reports WHERE id=$1`, id)
	var remaining int
	if err := owner.QueryRow(t.Context(), `SELECT count(*) FROM portal_hosting_notice_outcomes WHERE report_id=$1`, id).
		Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("purging the case left %d outcome records: %v", remaining, err)
	}
}

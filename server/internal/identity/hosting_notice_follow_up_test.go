package identity

// cspell:words Indberetteren besked

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
)

func hostingFollowUpForm(token, id, kind string) url.Values {
	return url.Values{
		"csrf_token": {token}, "lang": {"en"}, "report": {id}, "revision": {"1"}, "kind": {kind},
		"day": {copenhagenToday()}, "note": {"Phoned and explained the <fictional> decision."},
	}
}

// failHostingFixtureOutcome leaves the reporter's email as a lost reply from the mail server does.
func failHostingFixtureOutcome(t *testing.T, id string) {
	t.Helper()
	fixtureExec(t, migrationDB(t), `UPDATE portal_hosting_notice_outcomes SET state='unconfirmed',attempt_count=1 WHERE report_id=$1`, id)
}

func postHostingFollowUp(t *testing.T, b *browserFixture, path string, form url.Values, want int, why string) {
	t.Helper()
	if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != want {
		t.Fatalf("%s returned %d, want %d", why, status, want)
	}
}

func TestHostingFollowUpClosesACaseWhoseEmailFailed(t *testing.T) {
	b := newBrowserFixture(t)
	enableUnconfirmedHostingMail(t, b)
	id := submitDecisionNotice(t, b)
	inbox := hostingNoticeInbox + "?report=" + id
	triageSignIn(t, b, "fixture-follow-up-customer", "fixture-follow-up-client", "client")
	postHostingFollowUp(t, b, hostingToldPath, hostingFollowUpForm(b.csrf(hostingNoticePath), id, reporterTold), http.StatusForbidden, "a customer recording a follow-up")
	postHostingFollowUp(t, b, hostingComplaintPath, hostingFollowUpForm(b.csrf(hostingNoticePath), id, hostingComplaint), http.StatusForbidden, "a customer recording a complaint")

	triageSignIn(t, b, "fixture-follow-up-operator", "operator-workspace", "operator")
	saveHostingFixtureDecision(t, b, id)
	told := hostingFollowUpForm(b.csrf(inbox), id, reporterTold)
	postHostingFollowUp(t, b, hostingToldPath, told, http.StatusBadRequest, "a follow-up before the email was sent")
	queue := url.Values{"csrf_token": {b.csrf(inbox)}, "lang": {"en"}, "report": {id}, "revision": {"1"}}
	postHostingFollowUp(t, b, hostingNoticeOutcomePath, queue, http.StatusSeeOther, "queueing the email")
	postHostingFollowUp(t, b, hostingToldPath, told, http.StatusBadRequest, "a follow-up while the email waits")
	if strings.Contains(mustPage(t, b, inbox), "Was the reporter told another way?") {
		t.Fatal("the page offers a follow-up while the email waits")
	}
	if err := b.svc.SendQueuedMail(t.Context()); !errors.Is(err, mail.ErrDeliveryUnconfirmed) {
		t.Fatal("the email did not stay unconfirmed", err)
	}
	if page := mustPage(t, b, inbox); !strings.Contains(page, "Was the reporter told another way?") || strings.Contains(page, "Was the customer told another way?") {
		t.Fatal("the page does not offer the follow-up for the reporter only")
	}
	for name, change := range map[string][2]string{
		"another party's kind":        {"kind", customerTold},
		"a complaint sent as told":    {"kind", hostingComplaint},
		"a decision that isn't there": {"revision", "2"},
		"tomorrow":                    {"day", time.Now().In(copenhagen).AddDate(0, 0, 1).Format(time.DateOnly)},
		"a day before the decision":   {"day", time.Now().In(copenhagen).AddDate(0, 0, -1).Format(time.DateOnly)},
		"a day that isn't one":        {"day", "2026-02-30"},
		"no note":                     {"note", " "},
		"a note over the limit":       {"note", strings.Repeat("æ", hostingFollowUpNoteLimit+1)},
	} {
		form := hostingFollowUpForm(told.Get("csrf_token"), id, reporterTold)
		form.Set(change[0], change[1])
		postHostingFollowUp(t, b, hostingToldPath, form, http.StatusBadRequest, name)
	}
	for range 2 {
		postHostingFollowUp(t, b, hostingToldPath, told, http.StatusSeeOther, "recording the call or its retry")
	}
	told.Set("note", "A different story.")
	postHostingFollowUp(t, b, hostingToldPath, told, http.StatusBadRequest, "changing a recorded note")
	page := mustPage(t, b, inbox)
	if !strings.Contains(page, "The reporter was told another way") || !strings.Contains(page, "Phoned and explained the &lt;fictional&gt; decision.") ||
		strings.Contains(page, "Was the reporter told another way?") || strings.Contains(page, "Check outcome email delivery") {
		t.Fatal("the case does not show the recorded call as plain text, once")
	}
	if !strings.Contains(mustPage(t, b, inbox+"&lang=da"), "Indberetteren fik besked på en anden måde") {
		t.Fatal("the Danish case does not show the recorded call")
	}
	if !slices.Contains(b.auditRows(), "operator "+hostingToldAction+" allowed") {
		t.Fatal("the operator's log does not show the recorded call")
	}
	// The case closed at the end of today, so it goes one year later and not before.
	db, now := migrationDB(t), time.Now()
	if n, err := PurgeClosedHostingReports(t.Context(), db, now.AddDate(1, 0, 0)); err != nil || n != 0 || !hostingReportExists(t, db, id) {
		t.Fatalf("the purge deleted %d reports too early: %v", n, err)
	}
	if n, err := PurgeClosedHostingReports(t.Context(), db, now.AddDate(1, 0, 2)); err != nil || n != 1 || hostingReportExists(t, db, id) {
		t.Fatalf("the purge deleted %d closed reports: %v", n, err)
	}
}

func TestHostingFollowUpAcceptsABlockedCustomerStatement(t *testing.T) {
	b, id, _, approval := hostingStatementFixture(t)
	mailFixture(t, b)
	postHostingFollowUp(t, b, hostingNoticeStatementPath, approval, http.StatusSeeOther, "queueing the statement")
	form := hostingFollowUpForm(approval.Get("csrf_token"), id, customerTold)
	postHostingFollowUp(t, b, hostingToldPath, form, http.StatusBadRequest, "a follow-up while the statement waits")
	fixtureExec(t, migrationDB(t), `UPDATE portal_contacts SET email='replacement@example.invalid',revision=revision+1
 WHERE client_id='private-client-key'`)
	if err := b.svc.SendQueuedMail(t.Context()); err != nil {
		t.Fatal(err)
	}
	postHostingFollowUp(t, b, hostingToldPath, form, http.StatusSeeOther, "recording the letter")
	page := mustPage(t, b, hostingNoticeInbox+"?report="+id)
	if !strings.Contains(page, "The customer was told another way") || strings.Contains(page, "Customer notice paused") {
		t.Fatal("the case does not show that the customer was told")
	}
}

func TestHostingComplaintKeepsTheCaseUntilANewDecision(t *testing.T) {
	b := newBrowserFixture(t)
	id := submitDecisionNotice(t, b)
	db := migrationDB(t)
	fixtureExec(t, db, `UPDATE portal_issue_reports SET category='child-safety',reporter_email='' WHERE id=$1`, id)
	triageSignIn(t, b, "fixture-complaint-operator", "operator-workspace", "operator")
	inbox := hostingNoticeInbox + "?report=" + id
	complaint := hostingFollowUpForm(b.csrf(inbox), id, hostingComplaint)
	complaint.Set("note", "")
	postHostingFollowUp(t, b, hostingComplaintPath, complaint, http.StatusBadRequest, "a complaint without a decision")
	saveHostingFixtureDecision(t, b, id)
	if !strings.Contains(mustPage(t, b, inbox), "Complaint about the decision") {
		t.Fatal("the page does not offer to record a complaint")
	}
	complaint.Set("kind", reporterTold)
	postHostingFollowUp(t, b, hostingComplaintPath, complaint, http.StatusBadRequest, "another kind sent as a complaint")
	complaint.Set("kind", hostingComplaint)
	for range 2 {
		postHostingFollowUp(t, b, hostingComplaintPath, complaint, http.StatusSeeOther, "recording the complaint or its retry")
	}
	if page := mustPage(t, b, inbox); !strings.Contains(page, "Complaint received") || strings.Contains(page, "Complaint about the decision") {
		t.Fatal("the case does not show the open complaint once")
	}
	if !slices.Contains(b.auditRows(), "operator "+hostingComplaintAction+" allowed") {
		t.Fatal("the operator's log does not show the complaint")
	}
	later := time.Now().AddDate(10, 0, 0)
	if n, err := PurgeClosedHostingReports(t.Context(), db, later); err != nil || n != 0 {
		t.Fatalf("the purge deleted %d reports with an open complaint: %v", n, err)
	}
	answer := hostingDecisionForm(b.csrf(inbox), id)
	answer.Set("revision", "1")
	postHostingFollowUp(t, b, hostingNoticeInbox, answer, http.StatusSeeOther, "answering the complaint")
	postHostingFollowUp(t, b, hostingComplaintPath, hostingFollowUpForm(b.csrf(inbox), id, hostingComplaint), http.StatusBadRequest, "a complaint about the replaced decision")
	if n, err := PurgeClosedHostingReports(t.Context(), db, later); err != nil || n != 1 {
		t.Fatalf("the purge deleted %d answered reports: %v", n, err)
	}
}

package identity

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func submitDecisionNotice(t *testing.T, b *browserFixture) string {
	t.Helper()
	form := hostingReceiptForm(t, b, "en")
	submitHostingReceiptNotice(t, b, form)
	return form.Get("submission_key")
}

func hostingDecisionForm(token, id string) url.Values {
	return url.Values{
		"csrf_token": {token}, "lang": {"en"},
		"report": {id}, "revision": {"0"}, "outcome": {"no-restriction"},
		"facts": {"The material identified was unavailable at review."}, "basis": {""}, "measure": {""},
		"redress": {"Reply with new evidence to request a further review."},
	}
}

func purgeHostingFixtureCase(t *testing.T, id string) {
	t.Helper()
	fixtureExec(t, migrationDB(t), `DELETE FROM portal_issue_reports WHERE id=$1`, id)
}

func TestHostingNoticeDecisionKeepsOrderedHistoryAndRejectsChangedRetries(t *testing.T) {
	b := newBrowserFixture(t)
	id := submitDecisionNotice(t, b)
	triageSignIn(t, b, "fixture-decision-operator", "operator-workspace", "operator")
	form := hostingDecisionForm(b.csrf(hostingNoticeInbox+"?report="+id), id)
	for range 2 {
		status, _, headers := b.request(http.MethodPost, hostingNoticeInbox, form, b.site.URL)
		if status != http.StatusSeeOther || headers.Get("Location") != hostingNoticeInbox+"?lang=en&report="+id+"#hosting-decisions" {
			t.Fatalf("recording the decision or retry returned %d", status)
		}
	}
	form.Set("facts", "An earlier decision was changed after recording.")
	if status, _, _ := b.request(http.MethodPost, hostingNoticeInbox, form, b.site.URL); status != http.StatusBadRequest {
		t.Fatalf("a changed retry was accepted: %d", status)
	}
	form.Set("lang", "da")
	form.Set("revision", "1")
	form.Set("outcome", "restriction")
	form.Set("facts", "The corrected review identifies <fictional> material.")
	if status, _, _ := b.request(http.MethodPost, hostingNoticeInbox, form, b.site.URL); status != http.StatusBadRequest {
		t.Fatalf("a restriction without its measure and ground was accepted: %d", status)
	}
	form.Set("basis", "Hosting agreement, fictional article 4.")
	form.Set("measure", "Access to the cited item was disabled for one week.")
	if status, _, _ := b.request(http.MethodPost, hostingNoticeInbox, form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("recording an updated decision returned %d", status)
	}
	page := mustPage(t, b, hostingNoticeInbox+"?lang=da&report="+id)
	first := strings.Index(page, "The material identified was unavailable at review.")
	second := strings.Index(page, "The corrected review identifies &lt;fictional&gt; material.")
	if first < 0 || second < 0 || second > first || strings.Count(page, "The material identified was unavailable at review.") != 1 ||
		strings.Contains(page, "<fictional>") || !strings.Contains(page, "Beslutninger") {
		t.Fatal("the case does not show both decisions in order as plain text")
	}
	purgeHostingFixtureCase(t, id)
	var remaining int
	if err := migrationDB(t).QueryRow(t.Context(), `SELECT count(*) FROM portal_hosting_notice_decisions WHERE report_id=$1`, id).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("purging the notice left %d decision records: %v", remaining, err)
	}
}

func TestHostingNoticeDecisionUsesAnEnabledHumanHostingCase(t *testing.T) {
	b := newBrowserFixture(t)
	id := submitDecisionNotice(t, b)
	triageSignIn(t, b, "fixture-decision-customer", "fixture-decision-workspace", "client")
	form := hostingDecisionForm(b.csrf(hostingNoticePath), id)
	if status, _, _ := b.request(http.MethodPost, hostingNoticeInbox, form, b.site.URL); status != http.StatusForbidden {
		t.Fatalf("a client submitting a hosting decision received %d", status)
	}
	triageSignIn(t, b, "fixture-decision-operator", "operator-workspace", "operator")
	form = hostingDecisionForm(b.csrf(hostingNoticeInbox+"?report="+id), id)
	problem := secret()
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_issue_reports
 (id,locale,kind,category,location,reason,reporter_name,reporter_email,input_hash)
 VALUES($1,'en','problem','display','','Fictional layout problem','','',decode(repeat('00',32),'hex'))`, problem)
	form.Set("report", problem)
	if status, _, _ := b.request(http.MethodPost, hostingNoticeInbox, form, b.site.URL); status != http.StatusBadRequest {
		t.Fatalf("an everyday problem accepted a hosting decision: %d", status)
	}
	form.Set("report", id)
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-hosting-notices"}, []any{true, false})
	if status, _, _ := b.request(http.MethodPost, hostingNoticeInbox, form, b.site.URL); status != http.StatusNotFound {
		t.Fatalf("the closed feature accepted a decision: %d", status)
	}
}

func TestHostingNoticeDecisionAcceptsMaximumUnicodeForm(t *testing.T) {
	b := newBrowserFixture(t)
	id := submitDecisionNotice(t, b)
	triageSignIn(t, b, "fixture-unicode-decision-operator", "operator-workspace", "operator")
	form := hostingDecisionForm(b.csrf(hostingNoticeInbox+"?report="+id), id)
	form.Set("lang", "da")
	form.Set("outcome", "restriction")
	form.Set("facts", strings.Repeat("🧪", 2000))
	form.Set("basis", strings.Repeat("🧪", 600))
	form.Set("measure", strings.Repeat("🧪", 900))
	form.Set("redress", strings.Repeat("🧪", 1000))
	if status, _, _ := b.request(http.MethodPost, hostingNoticeInbox, form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the longest valid encoded decision returned %d", status)
	}
	form.Set("revision", "1")
	form.Set("facts", strings.Repeat("æ", 2001))
	if status, _, _ := b.request(http.MethodPost, hostingNoticeInbox, form, b.site.URL); status != http.StatusBadRequest {
		t.Fatalf("a decision over the character limit returned %d", status)
	}
}

package identity

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/websitecheck"
)

const overviewPath = "/portal/operator?lang="

func TestOperatorOverviewPrioritizesReturnedMailAndNewRequests(t *testing.T) {
	b, _ := returnedEmailFixture(t)
	for lang, empty := range map[string]string{"en": "Nothing needs your attention.", "da": "Der er ikke noget, du skal tage dig af."} {
		expectText(t, mustPage(t, b, overviewPath+lang), empty)
	}
	const id = "AAAAAAAAAAAAAAAAAAAAAAAAAA"
	seedTriageRequest(t, b, id, "Bakery & Coffee", time.Now())
	form := returnedEmailForm(b, "invoice", "2026-01-15")
	sendReturnedEmailForm(t, b, recordReturnedEmailPath, form, http.StatusSeeOther)
	for _, test := range []struct{ lang, title, invoice, address, offer string }{
		{"en", "Overview", "The invoice email did not arrive.", "Check address", "Prepare offer"},
		{"da", "Oversigt", "E-mailen med fakturaen kom ikke frem.", "Tjek adresse", "Forbered tilbud"},
	} {
		page := mustPage(t, b, overviewPath+test.lang)
		expectText(t, page, "<h1>"+test.title+"</h1>", test.invoice, test.address, test.offer,
			"workspace=private-client-key#returned-emails", "/operator/requests/"+id+"?lang="+test.lang, "Bakery &amp; Coffee")
		if strings.Index(page, test.invoice) > strings.Index(page, test.offer) ||
			strings.Count(page, ">"+test.offer+"</a>") != 1 || strings.Count(page, ">"+test.address+"</a>") != 1 ||
			strings.Contains(page, "hostile-brief") || strings.Contains(page, "old@example.invalid") {
			t.Errorf("%s overview should show the returned email first and one action per task, without private detail", test.lang)
		}
	}
	sendReturnedEmailForm(t, b, handleReturnedEmailPath, form, http.StatusSeeOther)
	if strings.Contains(mustPage(t, b, "/portal/?lang=en"), "Check address") {
		t.Error("handled email still appears on sign-in")
	}
	sharingFlags(t, b, true, true, true, true, false)
	if page := mustPage(t, b, overviewPath+"en"); strings.Contains(page, "Prepare offer") {
		t.Error("overview showed an offer action while sharing was paused")
	}
	triageFlags(t, b, true, true, false)
	page := mustPage(t, b, overviewPath+"en")
	if strings.Contains(page, "/operator/requests") || strings.Contains(page, "Nothing needs your attention.") ||
		!strings.Contains(page, "Projects are unavailable.") {
		t.Error("closed inbox should show no private tasks or false all-clear")
	}
}

func TestOperatorOverviewFindsUnansweredFeedback(t *testing.T) {
	b, _ := answeredDeliveryFixture(t, "question")
	for lang, action := range map[string]string{"en": "Read message", "da": "Læs besked"} {
		page := mustPage(t, b, overviewPath+lang)
		expectText(t, page, action, progressOperatorPath+"?lang="+lang+"#customer-feedback")
	}
	setFixtureHandoffProgress(t, b, false)
	paused := mustPage(t, b, overviewPath+"en")
	expectText(t, paused, "You can’t read messages right now.", "offer=feedback")
	if strings.Contains(paused, "#customer-feedback") || strings.Contains(paused, "Nothing needs your attention.") {
		t.Error("paused progress should keep unanswered messages visible without a dead link")
	}
	setFixtureHandoffProgress(t, b, true)
	form := workNativeForm(t, mustPage(t, b, progressOperatorPath+"?lang=en"), "feedback-handled")
	postProgressAction(t, b, "feedback-handled", form)
	if strings.Contains(mustPage(t, b, overviewPath+"en"), "Read message") {
		t.Fatal("handled feedback still needs attention")
	}

	// A month after the delivery the operator writes to the customer once, about one of two things.
	owner := migrationDB(t)
	fixtureExec(t, owner, `DELETE FROM portal_project_feedback`)
	actions := map[string]map[string]string{
		"month-check":  {"en": "Ask the customer", "da": "Spørg kunden"},
		"show-project": {"en": "Ask if we may show it", "da": "Spørg, om vi må vise det"},
	}
	expectAsk := func(name, want string) {
		t.Helper()
		for _, lang := range []string{"en", "da"} {
			overview, project := mustPage(t, b, overviewPath+lang), mustPage(t, b, progressOperatorPath+"?lang="+lang)
			for ask, action := range actions {
				listed := ask == want
				if strings.Contains(overview, action[lang]) != listed || strings.Contains(overview, "#"+ask) != listed ||
					strings.Contains(project, `id="`+ask+`"`) != listed {
					t.Errorf("%s: %s in %s should be shown: %t", name, ask, lang, listed)
				}
			}
		}
	}
	for _, trial := range []struct{ name, change, want string }{
		{"after 29 days", `UPDATE portal_project_handoffs SET verified_at=now()-interval '29 days'`, ""},
		{"after 31 days", `UPDATE portal_project_handoffs SET verified_at=now()-interval '31 days'`, "month-check"},
		{"after 45 days", `UPDATE portal_project_handoffs SET verified_at=now()-interval '45 days'`, ""},
		{"a part of the work", `UPDATE portal_project_handoffs SET verified_at=now()-interval '31 days',outcome='partial'`, ""},
		{"all of the work", `UPDATE portal_project_handoffs SET outcome='complete'`, "month-check"},
		{"a problem", `INSERT INTO portal_project_feedback(request_id,client_id,outcome,details) SELECT request_id,client_id,'problem','Fictional problem' FROM portal_project_handoffs`, ""},
		{"no answer", `DELETE FROM portal_project_feedback`, "month-check"},
		{"it works", `INSERT INTO portal_project_feedback(request_id,client_id,outcome,details) SELECT request_id,client_id,'works','' FROM portal_project_handoffs`, "show-project"},
		{"it works, after 45 days", `UPDATE portal_project_handoffs SET verified_at=now()-interval '45 days'`, ""},
		{"it works, after 31 days", `UPDATE portal_project_handoffs SET verified_at=now()-interval '31 days'`, "show-project"},
	} {
		fixtureExec(t, owner, trial.change)
		expectAsk(trial.name, trial.want)
	}
	fixtureExec(t, owner, archiveListedProject, proposalRequestID)
	expectAsk("a satisfied customer of a closed project", "")
	fixtureExec(t, owner, `DELETE FROM portal_project_feedback`)
	expectAsk("a closed project", "")
}

func TestOperatorOverviewDropsTasksWhenOperatorAccessEnds(t *testing.T) {
	b, _ := returnedEmailFixture(t)
	seedTriageRequest(t, b, "AAAAAAAAAAAAAAAAAAAAAAAAAA", "Private bakery", time.Now())
	status, body := requestAfterReadRevocation(t, b, "inbox.workspace,inbox.stage", overviewPath+"en", "returned-operator")
	if status != http.StatusForbidden || strings.Contains(body, "Private bakery") {
		t.Errorf("overview did not withhold tasks after revocation, status %d", status)
	}
}

func TestOperatorOverviewShowsOutagesBeforeOffers(t *testing.T) {
	b, _, _ := hostedWebsiteFixture(t)
	saveWebsite(t, b, fixtureWebsite, http.StatusSeeOther)
	for range 2 {
		websiteInterval(t, b, websitecheck.Failed)
	}
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_workspaces(id) VALUES('private-client-key') ON CONFLICT DO NOTHING;
 INSERT INTO portal_workspace_settings(workspace_id,display_name) VALUES('private-client-key','North & Co')`)
	sendReturnedEmailForm(t, b, recordReturnedEmailPath, returnedEmailForm(b, "invoice", "2026-01-15"), http.StatusSeeOther)
	for i, letter := range []string{"B", "C", "D", "E", "F", "G"} {
		seedTriageRequest(t, b, strings.Repeat(letter, 26), "Bakery "+letter, time.Now().Add(time.Duration(i)*time.Minute))
	}
	// Closed work must not count against the five tasks, or hide the outage or the returned email.
	fixtureExec(t, migrationDB(t), archiveListedProject, proposalRequestID)
	old := secret()
	seedTriageRequest(t, b, old, "Another closed request", time.Now().Add(-time.Hour))
	fixtureExec(t, migrationDB(t), archiveListedProject, old)
	page := mustPage(t, b, overviewPath+"en")
	expectText(t, page, "The website is down.", "#hosted-website", "Check address", "Bakery B", "Bakery F", "View all", "offer=needs-offer")
	if strings.Index(page, "Check website") > strings.Index(page, "Check address") || strings.Index(page, "Check address") > strings.Index(page, "Bakery B") || strings.Contains(page, "Bakery G") {
		t.Error("the outage should come before the first five projects waiting for an offer")
	}
	expectText(t, page, "Fictional proposal request</h2><p>North &amp; Co</p>", "Bakery B</h2><p>North &amp; Co</p>")
	websiteFlags(t, b, false)
	if strings.Contains(mustPage(t, b, overviewPath+"en"), "Check website") {
		t.Error("an outage was still shown while website checks were paused")
	}
}

func TestOperatorOverviewUnsettledPayment(t *testing.T) {
	b, stripe := withdrawnPaidOrder(t)
	fixtureExec(t, migrationDB(t), archiveListedProject, proposalRequestID)
	triageSignIn(t, b, "refund-operator", "operator-workspace", "operator")
	expectText(t, mustPage(t, b, overviewPath+"en"), "Check the refund by", "#order-heading")
	refundSession(t, b, stripe, "evt_refund", 375000, 300000)
	if strings.Contains(mustPage(t, b, overviewPath+"en"), "Check payment") {
		t.Error("settled refund still needs attention")
	}
}

func TestOperatorOverviewCodeAndEmailFollowUp(t *testing.T) {
	b, _, m := stoppedProjectMail(t)
	triageSignIn(t, b, "attention-operator", "operator-workspace", "operator")
	fixtureExec(t, migrationDB(t), endProject+"; "+endHosting+"; "+lateStop)
	fixtureExec(t, migrationDB(t), archiveListedProject, proposalRequestID)
	expectText(t, mustPage(t, b, overviewPath+"en"), "Check code", "#project-code-handoff")
	snapshotFlags(t, b, false)
	if strings.Contains(mustPage(t, b, overviewPath+"en"), "Check code") {
		t.Error("paused code collection still needs attention")
	}
	snapshotFlags(t, b, true)
	recordStop(t, b)
	m.fail = true
	refuseMailThreeTimes(t, b, "portal_code_mails")
	page := mustPage(t, b, overviewPath+"en")
	expectText(t, page, "An email did not arrive.", "Check address", "workspace=private-client-key#returned-emails")
	if strings.Contains(page, "Check code") {
		t.Error("the code is now available")
	}
}

func TestOperatorOverviewDeliveryDeadlineAndReview(t *testing.T) {
	b := orderWithDeliveryDate(t)
	triageSignIn(t, b, "date-operator", "operator-workspace", "operator")
	placeDaysAgo(t, 19)
	expectText(t, mustPage(t, b, overviewPath+"en"), "Delivery is due within three days.", "#project-progress")
	placeDaysAgo(t, 22)
	expectText(t, mustPage(t, b, overviewPath+"en"), "The delivery date has passed.")
	owner := migrationDB(t)
	fixtureExec(t, owner, archiveListedProject, proposalRequestID)
	if strings.Contains(mustPage(t, b, overviewPath+"en"), "Check progress") {
		t.Error("closed project still has a date reminder")
	}
	fixtureExec(t, owner, "DELETE FROM portal_project_archives")
	seedProjectHandoffReady(t, migrationDB(t))
	expectText(t, mustPage(t, b, overviewPath+"en"), "Review delivery", "#review-delivery")
	confirmProjectHandoff(t, b, progressOperatorPath)
	page := mustPage(t, b, overviewPath+"en")
	if strings.Contains(page, "Review delivery") || strings.Contains(page, "The delivery date has passed.") {
		t.Error("delivered work is still in the queue")
	}
}

func TestOperatorOverviewFindsDraftsMissingTerms(t *testing.T) {
	b := sharingFixtureWithSchedule(t, false)
	for _, lang := range []string{"en", "da"} {
		path := progressOperatorPath + "?lang=" + lang
		expectText(t, mustPage(t, b, overviewPath+lang), path+`#offer"`)
		page := mustPage(t, b, path)
		if !strings.Contains(page, `id="offer"`) || strings.Contains(page, `id="latest-private-offer"`) {
			t.Error("an incomplete draft should open the offer history without a share shortcut")
		}
	}
}

func TestOperatorOverviewAReadFailureIsNotAnEmptyList(t *testing.T) {
	b := sharingFixture(t)
	expectText(t, mustPage(t, b, overviewPath+"en"), "Review offer")
	owner := migrationDB(t)
	cleanupFixtureDDL(t, owner, "GRANT SELECT ON portal_mail_outbox TO portal_runtime")
	fixtureExec(t, owner, "REVOKE SELECT ON portal_mail_outbox FROM portal_runtime")
	status, page, _ := b.request(http.MethodGet, overviewPath+"en", nil, "")
	if status != http.StatusServiceUnavailable || strings.Contains(page, "Nothing needs your attention.") || strings.Contains(page, "Review offer") {
		t.Errorf("a failed read must withhold the list and report unavailability, status %d", status)
	}
}

func TestOperatorOverviewUrgencyAndCustomerNames(t *testing.T) {
	d := pageData{Lang: "en", TriageEnabled: true}
	alerts := triagePageData{
		Payments:      []paymentAttention{{Request: proposalRequestID}},
		WebsiteAlerts: []hostedWebsite{{Request: proposalRequestID, Result: "failed"}},
		CodeAttention: []codeAttention{{Request: proposalRequestID}},
		ReturnedMail:  []returnedEmail{{Name: "Example", Workspace: "example", Kind: "offer"}},

		ContentAttention: []codeAttention{{Request: proposalRequestID}},
	}
	d.urgentTasks(alerts)
	d.followUpTasks(alerts)
	want := []string{"Check website", "Check payment", "Check address", "Check code", "Check records"}
	if len(d.OperatorTasks) != len(want) {
		t.Fatalf("got %d tasks, want %d", len(d.OperatorTasks), len(want))
	}
	for i, action := range want {
		if d.OperatorTasks[i].Action != action {
			t.Errorf("task %d is %q, want %q", i, d.OperatorTasks[i].Action, action)
		}
	}
	d.OperatorTasks = []operatorTask{{Title: "Bakery", Customer: "Bakery", Reason: "Waiting", Path: "/operator/requests", Action: "Check"}}
	var html strings.Builder
	if err := browserPage.ExecuteTemplate(&html, "operator-overview", d); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html.String(), "<p>Bakery</p>") {
		t.Error("the project and customer have the same name but the heading is repeated")
	}
}

func TestOperatorOverviewUsesTheCurrentApplicationTitle(t *testing.T) {
	b, state := registerApplicationForRefresh(t)
	registerFromFile(t, b, refreshedApplicationFile(), 2)
	p := authenticateExistingMember(t, b, sharedOperator)
	page := pageData{OperatorTasks: []operatorTask{{Request: state.Request}}}
	if err := b.svc.labelAlerts(t.Context(), p, &page); err != nil {
		t.Fatal(err)
	}
	if page.OperatorTasks[0].Title != refreshedApplicationTitle {
		t.Error("the alert still shows the original application title")
	}
}

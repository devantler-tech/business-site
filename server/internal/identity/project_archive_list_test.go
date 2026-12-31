package identity

// cspell:words projekter besked

import (
	"context"
	"errors"
	"fmt"
	"html"
	"maps"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
)

// Seed the archive independently from the existing closure of a request.
// The list, reminders and activity counts must each check the archive itself.
const archiveListedProject = `INSERT INTO public.portal_project_archives(request_id,client_id,operator_issuer,operator_subject)
 SELECT id,client_id,'https://operator.invalid','operator' FROM portal_requests WHERE id=$1`

func TestRetentionProjectListsSearchAndSelectAcrossPages(t *testing.T) {
	b := newBrowserFixture(t)
	sharingFlags(t, b, true, true, true, true, true)
	triageSignIn(t, b, "operator", "operator-workspace", "operator")
	owner := migrationDB(t)
	now := time.Now()
	const path = "/portal/operator/requests?lang="
	for i := 0; i <= triagePageSize; i++ {
		id := strings.Repeat("A", 25) + string(rune('A'+i))
		seedTriageRequest(t, b, id, fmt.Sprintf("Old shop %02d", i), now.Add(-time.Hour))
		fixtureExec(t, owner, archiveListedProject, id)
	}
	const cancelled = "CCCCCCCCCCCCCCCCCCCCCCCCCC"
	seedTriageRequest(t, b, cancelled, "Cancelled shop", now)
	fixtureExec(t, owner, `INSERT INTO portal_request_closures(request_id,client_id,client_issuer,client_subject,agreed_notice)
 SELECT id,client_id,'https://customer.invalid','customer','What cancelling means.' FROM portal_requests WHERE id=$1`, cancelled)
	const bakery = "BBBBBBBBBBBBBBBBBBBBBBBBBB"
	seedTriageRequest(t, b, bakery, "New shop", now)
	seedTriageRequest(t, b, "DDDDDDDDDDDDDDDDDDDDDDDDDD", "New bakery", now)
	for _, w := range []struct{ lang, active, closed, button, current, ended string }{
		{"en", "Active", "Closed", "Close selected projects", "Active", "Closed"},
		{"da", "Aktive", "Lukkede", "Luk valgte projekter", "Aktivt", "Lukket"},
	} {
		inbox := mustPage(t, b, path+w.lang)
		expectText(t, inbox, `aria-current="page">`+w.active, path+w.lang+`&amp;state=closed" aria-current="false">`+w.closed, "New shop", "New bakery",
			`type="checkbox" form="close-projects" name="project" value="`+bakery+`"`, `id="close-projects" method="post" action="/portal/operator/requests/archive"`,
			`name="action" value="close">`+w.button)
		if strings.Count(inbox, `name="project"`) != 2 || strings.Count(inbox, w.button) != 1 || strings.Contains(inbox, "Old shop") ||
			strings.Contains(inbox, "Cancelled shop") || strings.Contains(inbox, `rel="next"`) {
			t.Errorf("%s active list leaked a closure or lost a selection", w.lang)
		}
		overview := mustPage(t, b, overviewPath+w.lang)
		expectText(t, overview, "New shop", "New bakery")
		if strings.Contains(overview, "Old shop") || strings.Contains(overview, "Cancelled shop") {
			t.Errorf("%s overview still asks for work on a closed project", w.lang)
		}
		closed := mustPage(t, b, path+w.lang+"&state=closed")
		expectText(t, closed, `aria-current="page">`+w.closed, "Old shop 00", "Old shop 19")
		next := regexp.MustCompile(`href="([^"]+)" rel="next"`).FindStringSubmatch(closed)
		if len(next) != 2 || strings.Contains(closed, "New shop") || strings.Contains(closed, "close-projects") {
			t.Fatalf("%s closed list has no next page or offers to close again", w.lang)
		}
		second := mustPage(t, b, html.UnescapeString(next[1]))
		expectText(t, second, "Old shop 20", "Cancelled shop", `&amp;state=closed&amp;cursor=`)
		if strings.Contains(second, "New shop") || strings.Contains(second, "Old shop 00") {
			t.Error("closed list lost its position or state")
		}
		for _, state := range []string{"", "&state=closed"} {
			found := mustPage(t, b, path+w.lang+state+"&q=shop")
			expectText(t, found, "Old shop 00", "<span>"+w.ended+"</span>")
			next = regexp.MustCompile(`href="([^"]+)" rel="next"`).FindStringSubmatch(found)
			if len(next) != 2 {
				t.Fatal("search did not include both lists")
			}
			last := mustPage(t, b, html.UnescapeString(next[1]))
			expectText(t, last, "New shop", "Cancelled shop", "<span>"+w.ended+"</span>", "<span>"+w.current+"</span>")
			if strings.Contains(last, "New bakery") || strings.Count(last, `name="project"`) != 1 {
				t.Error("search lost the term or offered to close a cancellation")
			}
		}
	}
	for _, state := range []string{"state=other", "state=closed&state=closed"} {
		if code, _, _ := b.request("GET", path+"en&"+state, nil, ""); code != 400 {
			t.Errorf("invalid project list accepted: %d", code)
		}
	}
}

func TestRetentionArchivedProjectDropsQueuedReminders(t *testing.T) {
	b := sharedOfferFixture(t, "8 days")
	fixtureExec(t, b.pool, queueWaitingMail)
	var queued int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_operator_mails WHERE kind='offer-waiting'`).Scan(&queued); err != nil || queued != 1 {
		t.Fatal("missing initial offer reminder", queued, err)
	}
	fixtureExec(t, migrationDB(t), archiveListedProject, proposalRequestID)
	waitingMails(t, b)
}

func TestRetentionArchivedProjectHidesActivityButKeepsItsHistory(t *testing.T) {
	r := newReport(t, false)
	id := r.review(t, "Please fix the missing link.", "fix", "legal")
	setEligibilityFlags(t, r.browserFixture, agentHistoryFlags())
	read := func(request string) *agentActivity { return r.history(t, request) }
	list := func(closed bool) []projectRequest {
		t.Helper()
		items, err := r.svc.readTriage(t.Context(), r.operator, "", triageCursor{}, triageListQuery{ClosedOnly: closed})
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	before := read("")
	if len(before.Projects) != 1 || len(before.Needs) != 1 || before.Needs[0].Request != id || len(list(false)) != 2 {
		t.Fatal("a completed build hid ongoing maintenance")
	}
	fixtureExec(t, r.owner, archiveListedProject, proposalRequestID)
	if after := read(""); len(after.Projects) != 0 || len(after.Needs) != 0 || len(list(false)) != 0 || len(list(true)) != 2 {
		t.Error("closing left a project or a linked request in the daily view")
	}
	if len(read(proposalRequestID).History) == 0 {
		t.Error("closing hid the project history on its own page")
	}
	// The customer can still write while hosting runs out.
	fixtureExec(t, r.owner, `UPDATE portal_project_archives SET closed_at=closed_at-interval '2 hours'`)
	if after := read(""); len(after.Needs) != 1 || after.Needs[0].Request != id || len(list(false)) != 1 || list(false)[0].ID != id || len(list(true)) != 1 {
		t.Error("a request sent after closing is missing from the daily view")
	}
}

// An agent can stop on work that a customer reopened after the project was closed.
func TestRetentionStopAfterClosingNeedsAnAnswer(t *testing.T) {
	r := newReport(t, false)
	id := r.review(t, "Please fix the missing link.", "fix", "legal")
	setEligibilityFlags(t, r.browserFixture, without(agentHistoryFlags(), "portal-agent-activity"))
	fixtureExec(t, r.owner, archiveListedProject, proposalRequestID)
	stops := func(want int) {
		t.Helper()
		items, err := r.svc.readInboxStops(t.Context(), r.operator)
		if err != nil || len(items) != want || want == 1 && items[0].Request != id {
			t.Errorf("found %+v, want %d stops: %v", items, want, err)
		}
	}
	stops(0)
	// The request is older than the closing and its latest stop is newer.
	fixtureExec(t, r.owner, `UPDATE portal_requests SET submitted_at=submitted_at-interval '3 hours' WHERE id=$1`, id)
	fixtureExec(t, r.owner, `UPDATE portal_project_archives SET closed_at=closed_at-interval '1 hour'`)
	stops(1)
}

func maintenanceOperator(t *testing.T, q *queueFixture) Principal {
	t.Helper()
	activityOperator(t, q.browserFixture)
	return authenticateExistingMember(t, q.browserFixture, sharedOperator)
}

func TestRetentionArchivedProjectKeepsItsMaintenanceStops(t *testing.T) {
	q, _, task := newFixQueueFixture(t)
	operator := maintenanceOperator(t, q)
	q.release(t, q.claims(t, proposalRequestID, task), "security")
	setEligibilityFlags(t, q.browserFixture, agentHistoryFlags())
	for range 2 {
		stops, err := q.svc.readInboxStops(t.Context(), operator)
		if err != nil || len(stops) != 1 || !stops[0].Task {
			t.Fatal("the maintenance stop is missing from the inbox", stops, err)
		}
		activity, err := q.svc.readAgentActivity(t.Context(), operator, "en", "")
		if err != nil || len(activity.Needs) != 1 || activity.Needs[0].Stop.Task != task {
			t.Fatal("the maintenance stop is missing from the activity", err)
		}
		expectText(t, mustPage(t, q.browserFixture, overviewPath+"en"), "#work-answer")
		fixtureExec(t, q.owner, archiveListedProject+" ON CONFLICT DO NOTHING", proposalRequestID)
	}
	setEligibilityFlags(t, q.browserFixture, without(agentHistoryFlags(), "portal-agent-activity"))
	expectText(t, mustPage(t, q.browserFixture, overviewPath+"en"), "#work-attention")
}

func TestRetentionFeedbackAfterClosingNeedsAnAnswer(t *testing.T) {
	for _, response := range []string{"question", "problem"} {
		t.Run(response, func(t *testing.T) {
			checkFeedbackAfterClosing(t, response)
		})
	}
}

func checkFeedbackAfterClosing(t *testing.T, response string) {
	t.Helper()
	b, _ := answerDeliveryAfter(t, response, true)
	const replies = "/portal/operator/requests?lang=en&offer=feedback"
	for _, path := range []string{replies, "/portal/operator/requests?lang=en"} {
		page := mustPage(t, b, path)
		if !strings.Contains(page, "Customer needs an answer") || !strings.Contains(page, progressOperatorPath) {
			t.Errorf("%s is missing customer feedback", path)
		}
		if strings.Contains(page, "close-projects") {
			t.Error("feedback reopened a closed project")
		}
	}
	if !strings.Contains(mustPage(t, b, overviewPath+"da"), "Læs besked") {
		t.Error("the overview left out customer feedback")
	}
	page := mustPage(t, b, progressOperatorPath+"?lang=en")
	expectText(t, page, `class="button" href="#customer-feedback">Read feedback`)
	postProgressAction(t, b, "feedback-handled", workNativeForm(t, page, "feedback-handled"))
	if strings.Contains(mustPage(t, b, replies), proposalRequestID) || strings.Contains(operatorInbox(t, b, "en"), proposalRequestID) ||
		strings.Contains(mustPage(t, b, overviewPath+"en"), "Read message") {
		t.Error("answered feedback still appears on a closed project in the daily list")
	}
}

func TestRetentionQuestionAboutMaintenanceAfterClosing(t *testing.T) {
	q, _, task := newFixQueueFixture(t)
	m := mailFixture(t, q.browserFixture)
	setEligibilityFlags(t, q.browserFixture, questionFlags())
	fixtureExec(t, q.owner, archiveListedProject, proposalRequestID)
	fixtureExec(t, q.owner, "UPDATE portal_requests SET language='en'")
	askFixture(t, q, q.claims(t, proposalRequestID, task), "Which page is missing?")
	send := func() int { return len(deliverFixtureMail(t, q.browserFixture, m)) }
	if send() != 1 {
		t.Fatal("the customer did not receive the question")
	}
	fixtureExec(t, q.owner, "UPDATE portal_work_notices SET sent_at=now()-interval '73 hours' WHERE event>0")
	for range 2 {
		if send() != 2 {
			t.Fatal("a question about maintenance needs its one reminder even after closing")
		}
	}
	maintenanceOperator(t, q)
	for _, path := range []string{overviewPath + "en", operatorRequestInbox + "?lang=en"} {
		expectText(t, mustPage(t, q.browserFixture, path), "#work-questions")
	}
}

const archiveDeliveredProject = `INSERT INTO public.portal_project_archives(request_id,client_id,operator_issuer,operator_subject)
 SELECT request_id,client_id,'fixture','operator' FROM portal_orders`

const archiveWorkspaceForReminder = `INSERT INTO portal_workspaces(id) SELECT client_id FROM portal_requests ON CONFLICT DO NOTHING;
 INSERT INTO portal_workspace_archives(workspace_id,operator_issuer,operator_subject)
 SELECT DISTINCT client_id,'https://operator.invalid','operator' FROM portal_requests`

func TestRetentionWorkspaceClosingStopsOnlyOldSalesReminders(t *testing.T) {
	b := sharedOfferFixture(t, "8 days")
	fixtureExec(t, b.pool, queueWaitingMail)
	owner := migrationDB(t)
	fixtureExec(t, owner, archiveWorkspaceForReminder)
	seedTriageRequest(t, b, otherFixtureRequest, "A new project", time.Now().Add(-5*24*time.Hour))
	fixtureExec(t, owner, "UPDATE portal_workspace_archives SET archived_at=clock_timestamp()-interval '6 days'")
	waitingMails(t, b, operatorMailTexts["request"][0], requestWaitingSubject)
}

func TestRetentionWorkspaceDetailReleasesConnectionBeforeCodeSetting(t *testing.T) {
	b := operatorWithWorkspaceCustomer(t)
	if err := b.svc.LinkProjectCode(&fakeProjectCode{}); err != nil {
		t.Fatal(err)
	}
	gate := installReadProvider(t, b, "portal-project-code", 1, "portal-project-progress", "portal-project-code")
	resume := onceRelease(gate.release)
	defer resume()
	result := make(chan int, 1)
	go func() {
		status, _, _ := b.request("GET", customerWorkspacePath+"?workspace=fixture-workspace", nil, "")
		result <- status
	}()
	select {
	case <-gate.blocked:
		if got := b.svc.pool.Stat().AcquiredConns(); got != 0 {
			t.Errorf("workspace page held %d connections while checking code access", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the workspace page did not check the code setting")
	}
	resume()
	if got := <-result; got != 200 {
		t.Fatalf("workspace detail returned %d", got)
	}
}

func TestRetentionPausedHandoverStillProtectsPaidWork(t *testing.T) {
	b, _ := paidCollection(t)
	fixtureExec(t, migrationDB(t), endProject+"; "+endHosting+"; "+archiveDeliveredProject)
	collectionFlags(t, b, false)
	if !fixtureCodeOwed(t, b) {
		t.Error("pausing handover let the operator remove access before the customer could collect their code")
	}
}

func TestRetentionClosedDraftIsReadableWithoutADeadShareButton(t *testing.T) {
	b := sharingFixture(t)
	const detail = progressOperatorPath + "?lang="
	csrf := b.csrf(progressOperatorPath)
	const share = "/proposal-visibility"
	expectText(t, mustPage(t, b, detail+"en"), share)
	expectText(t, changeArchive(t, b, csrf, "close", proposalRequestID), "Project closed.")
	for _, lang := range []string{"en", "da"} {
		page := mustPage(t, b, detail+lang)
		expectText(t, page, "Version 1")
		for _, bad := range []string{share, "50 version", "latest-private-offer", "offer-follow-up"} {
			if strings.Contains(page, bad) {
				t.Errorf("closed project still shows %q", bad)
			}
		}
	}
	changeArchive(t, b, csrf, "reopen", proposalRequestID)
	expectText(t, mustPage(t, b, detail+"en"), share)
}

func TestRetentionReplyAfterClosingIsNewActivity(t *testing.T) {
	q, _, task := newFixQueueFixture(t)
	flags := agentHistoryFlags()
	maps.Copy(flags, questionFlags())
	setEligibilityFlags(t, q.browserFixture, flags)
	operator := maintenanceOperator(t, q)
	event := askFixture(t, q, q.claims(t, proposalRequestID, task), "Which page is missing?")
	fixtureExec(t, q.owner, archiveListedProject, proposalRequestID)
	active := func(why string) {
		t.Helper()
		if activity, err := q.svc.readAgentActivity(t.Context(), operator, "en", ""); err != nil || len(activity.Projects) != 1 {
			t.Errorf("%s is missing from activity (%v, %v)", why, activity, err)
		}
	}
	active("an unanswered question")
	if err := q.svc.answerQuestion(t.Context(), deliveryClient(t, q), proposalRequestID, event, projectFeedback{Answer: "answer", Details: "The front page."}, nil); err != nil {
		t.Fatal(err)
	}
	active("a new reply to an old question")
}

func TestRetentionClosedOrderFreesAPlaceForANewRequest(t *testing.T) {
	b := billingFixture(t)
	p := enroll(t, b.svc, b.f, "returning-customer", "private-client-key", "client")
	fundFixtureRequest(t, proposalRequestID)
	next := signUpLimitRequest()
	if _, err := b.svc.persistRequest(t.Context(), p, next, nil); !errors.Is(err, errRequestInProgress) {
		t.Fatalf("with an order in progress: %v", err)
	}
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_order_ends(order_id,last_month,source)
 SELECT id,date_trunc('month',now())+interval '1 month','stripe' FROM portal_orders;
 INSERT INTO portal_order_completions(order_id,operator_issuer,operator_subject) SELECT id,'fixture','operator' FROM portal_orders`)
	triageSignIn(t, b, "archivist", "operator-workspace", "operator")
	expectText(t, changeArchive(t, b, b.csrf(archiveProjectPage), "close", proposalRequestID), "Project closed.")
	if _, err := b.svc.persistRequest(t.Context(), p, next, nil); err != nil {
		t.Fatalf("after closing the order: %v", err)
	}
}

func TestRetentionProjectResultLanguageLink(t *testing.T) {
	b := sharingFixture(t)
	token := b.csrf(archiveProjectPage)
	for _, action := range []string{"close", "close", "reopen", "reopen"} {
		page := changeArchive(t, b, token, action, proposalRequestID)
		if !strings.Contains(page, `href="/portal/operator/requests?lang=da" lang="da"`) {
			t.Errorf("%s result does not link to the project list in Danish", action)
		}
	}
}

func TestRetentionCustomerHomeKeepsHostingUntilItEnds(t *testing.T) {
	b := billingFixture(t)
	fundFixtureRequest(t, proposalRequestID)
	owner := migrationDB(t)
	fixtureExec(t, owner, archiveListedProject, proposalRequestID)
	const home = "/portal/?lang=en"
	expectText(t, mustPage(t, b, home), proposalRequestID)
	fixtureExec(t, owner, `INSERT INTO portal_order_ends(order_id,last_month,source)
 SELECT id,date_trunc('month',now())-interval '1 month','stripe' FROM portal_orders`)
	if strings.Contains(mustPage(t, b, home), proposalRequestID) {
		t.Error("closed project is on Home after hosting ended")
	}
	expectText(t, mustPage(t, b, progressCustomerPath+"?lang=en"), "This project is closed.")
}

func TestRetentionClosureLinksToTheAgentEvenWithTheTimelineOff(t *testing.T) {
	q, _, task := newFixQueueFixture(t)
	q.claims(t, proposalRequestID, task)
	maintenanceOperator(t, q)
	page := mustPage(t, q.browserFixture, progressOperatorPath+"?lang=en")
	expectText(t, page, "An agent is still working")
	target := regexp.MustCompile(`href="[^"]*#([^"]+)">An agent is still working`).FindStringSubmatch(page)
	if len(target) != 2 || !strings.Contains(page, `id="`+target[1]+`"`) {
		t.Error("the reason for waiting links to a missing part of the page", target)
	}
}

func TestRetentionSaleClosesWhileAnotherMessageIsSent(t *testing.T) {
	b := sharedOfferFixture(t, "8 days")
	seedTriageRequest(t, b, otherFixtureRequest, "New booking", time.Now())
	fixtureExec(t, b.pool, queueOperatorMail)
	fixtureExec(t, b.pool, queueWaitingMail)
	m := mailFixture(t, b)
	if err := b.svc.EnableOperatorMail(operatorFixtureAddress); err != nil {
		t.Fatal(err)
	}
	first := operatorMailTexts["request"][0]
	if err := b.svc.EnableMail(mailerFunc(func(ctx context.Context, msg mail.Message) error {
		if msg.Subject == first {
			fixtureExec(t, migrationDB(t), archiveListedProject, proposalRequestID)
		}
		return m.Send(ctx, msg)
	})); err != nil {
		t.Fatal(err)
	}
	if err := b.svc.SendQueuedMail(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertOperatorSubjects(t, m, first)
}

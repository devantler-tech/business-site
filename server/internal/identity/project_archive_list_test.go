package identity

// cspell:words projekter

import (
	"fmt"
	"html"
	"regexp"
	"strings"
	"testing"
	"time"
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

func TestRetentionArchivedProjectKeepsItsMaintenanceStops(t *testing.T) {
	q, _, task := newFixQueueFixture(t)
	if err := q.svc.LinkOperators([]string{sharedOperator}); err != nil {
		t.Fatal(err)
	}
	q.as(sharedOperator)
	q.finish(q.start())
	operator := authenticateExistingMember(t, q.browserFixture, sharedOperator)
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
		fixtureExec(t, q.owner, archiveListedProject+" ON CONFLICT DO NOTHING", proposalRequestID)
	}
}

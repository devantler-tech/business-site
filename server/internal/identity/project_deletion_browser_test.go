package identity

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

const deleteProjectPath = "/portal/operator/requests/delete"

func TestWorkReviewProjectDeletionOneDecision(t *testing.T) {
	b := newBrowserFixture(t)
	triageFlags(t, b, true, true, true)
	triageSignIn(t, b, "archivist", "operator-workspace", "operator")
	ids := []string{proposalRequestID, otherFixtureRequest}
	for n, name := range []string{"<b>Old garden</b>", "Blue workshop"} {
		seedTriageRequest(t, b, ids[n], name, time.Now())
	}
	code := b.csrf(archiveProjectPage)
	changeArchive(t, b, code, "close", ids...)
	assertLog := captureProjectDeletions(t, b)
	expectText(t, mustPage(t, b, archiveProjectPage+"?lang=en"), "Delete for good")
	log := &testProjectJournal{}
	b.svc.customerDeletionJournal = log
	expectText(t, mustPage(t, b, archiveProjectPage+"?lang=da"), "Slet permanent")
	body := mustPage(t, b, "/portal/operator/requests?lang=en&state=closed")
	if strings.Count(body, `form="delete-projects"`) != 2 || strings.Count(body, `id="delete-projects"`) != 1 {
		t.Fatal("missing group controls")
	}
	v := url.Values{"lang": {"en"}, "csrf_token": {code}, "project": ids, "action": {"review"}}
	post := func(want int) string {
		t.Helper()
		got, text, _ := b.request(http.MethodPost, deleteProjectPath, v, b.site.URL)
		if got != want {
			t.Fatalf("post got %d want %d", got, want)
		}
		return text
	}
	review := func() {
		t.Helper()
		v.Del("confirm")
		v.Set("action", "review")
		text := post(200)
		expectText(t, text, "&lt;b&gt;Old garden&lt;/b&gt;", "Blue workshop", "cannot be undone", "files 0", "bookings 0")
		match := regexp.MustCompile(`name="confirm" value="([a-f0-9]{64})"`).FindStringSubmatch(text)
		if len(match) != 2 || strings.Contains(text, "<b>Old garden</b>") || strings.Contains(text, projectBackupWarning["en"]) {
			t.Fatal("confirmation is not bound to both projects")
		}
		v.Set("confirm", match[1])
		v.Set("action", "delete")
	}
	review()
	// A connected review never authorizes a deletion without that log.
	b.svc.customerDeletionJournal = nil
	post(400)
	b.svc.customerDeletionJournal = log
	v["project"] = ids[:1]
	post(400)
	v["project"] = ids
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_project_progress(request_id,client_id,revision,submission_key,stage,operator_issuer,operator_subject)
 SELECT id,client_id,1,$2,'awaiting-input','fixture','operator' FROM portal_requests WHERE id=$1`, ids[0], secret())
	post(400)
	if len(log.intents) != 0 {
		t.Fatal("stale confirmation reached journal")
	}
	review()
	log.intentErr = errors.New("recovery offline")
	if status, _, _ := b.request(http.MethodPost, deleteProjectPath, v, b.site.URL); status < 400 {
		t.Fatal("lost recovery log")
	}
	if len(log.confirmed) != 0 {
		t.Fatal("confirmed a rolled back project")
	}
	var preserved bool
	if err := owner.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_requests)=2
 AND NOT EXISTS(SELECT 1 FROM portal_operator_audit WHERE action='projects.delete')`).Scan(&preserved); err != nil || !preserved {
		t.Fatal("failed intent committed a partial deletion", err)
	}
	assertLog()
	log.intentErr = nil
	result := post(200)
	assertLog()
	expectText(t, result, "Deletion complete", "Old garden", "Blue workshop")
	if len(log.confirmed) != 2 || strings.Count(result, " · Deleted") != 2 {
		t.Fatal("missing result per project")
	}
	var clean bool
	if err := owner.QueryRow(t.Context(), `SELECT NOT EXISTS(SELECT 1 FROM portal_requests)
 AND NOT EXISTS(SELECT 1 FROM portal_project_progress)
 AND (SELECT count(*)=2 FROM portal_operator_audit WHERE action='projects.delete' AND actor_subject='archivist' AND target=ANY($1))`, ids).Scan(&clean); err != nil || !clean {
		t.Fatal("incomplete deletion or missing operator", err)
	}
}

func TestWorkReviewProjectDeletionOnlyOperator(t *testing.T) {
	b := billingFixture(t)
	b.svc.customerDeletionJournal = &testProjectJournal{}
	v := url.Values{"project": {proposalRequestID}, "action": {"review"}, "csrf_token": {b.csrf("/portal/requests/" + proposalRequestID)}}
	if status, _, _ := b.request(http.MethodPost, deleteProjectPath, v, b.site.URL); status != 403 {
		t.Fatal("customer", status)
	}
	agent := linkFixtureAgent(t, b, nil)
	if status, _, _ := agentRequest(t, b, b.site.Client(), http.MethodPost, deleteProjectPath, fixtureAgentToken(t, b, agent)); status != 401 && status != 403 {
		t.Fatal("agent", status)
	}
	triageSignIn(t, b, "operator", "operator-workspace", "operator")
	changeArchive(t, b, b.csrf(archiveProjectPage), "close", proposalRequestID)
	page := mustPage(t, b, archiveProjectPage+"?lang=en")
	if !regexp.MustCompile(`Review them from [0-9]{4}-01-01`).MatchString(page) || strings.Contains(page, "Delete for good") {
		t.Fatal("bookkeeping date or deletion control")
	}
}

func TestRetentionProjectDeletionWithoutJournal(t *testing.T) {
	for _, batch := range []struct {
		lang string
		ids  []string
	}{{"en", []string{proposalRequestID}}, {"da", []string{proposalRequestID, otherFixtureRequest}}} {
		t.Run(batch.lang, func(t *testing.T) {
			b := newBrowserFixture(t)
			triageFlags(t, b, true, true, true)
			triageSignIn(t, b, "archivist", "operator-workspace", "operator")
			for _, id := range batch.ids {
				seedTriageRequest(t, b, id, "Private orchard", time.Now())
			}
			code := b.csrf(archiveProjectPage)
			changeArchive(t, b, code, "close", batch.ids...)
			assertLog := captureProjectDeletions(t, b)
			// The pause belongs to the customer and is kept with the first project. Deleting that one
			// moves it to the next, which is part of the same confirmation.
			fixtureExec(t, migrationDB(t), `INSERT INTO portal_work_pauses(client_id,customer_record,paused,operator_incarnation,submission_key)
 SELECT client_id,min(id),false,gen_random_uuid(),$1 FROM portal_requests GROUP BY client_id`, secret())
			warning := projectBackupWarning[batch.lang]
			detail := mustPage(t, b, archiveProjectPage+"?lang="+batch.lang)
			if strings.Contains(detail, warning) {
				t.Fatal("warning outside confirmation")
			}
			v := url.Values{"lang": {batch.lang}, "csrf_token": {code}, "project": batch.ids, "action": {"review"}}
			status, page, _ := b.request(http.MethodPost, deleteProjectPath, v, b.site.URL)
			if status != http.StatusOK || strings.Count(page, warning) != 1 {
				t.Fatal("missing backup notice", status)
			}
			form := workNativeForm(t, page, "requests/delete")
			form.Set("action", "delete")
			assertLog()
			status, done, _ := b.request(http.MethodPost, deleteProjectPath, form, b.site.URL)
			if status != http.StatusOK || strings.Contains(done, warning) {
				t.Fatal("deletion", status)
			}
			var recorded int
			if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_operator_audit WHERE action='projects.delete' AND actor_subject='archivist' AND target=ANY($1)`, batch.ids).Scan(&recorded); err != nil || recorded != len(batch.ids) {
				t.Fatal("missing operator evidence", err)
			}
			assertLog(batch.ids...)
			if status, _, _ := b.request(http.MethodPost, deleteProjectPath, form, b.site.URL); status != http.StatusBadRequest {
				t.Fatal("repeat confirmation", status)
			}
			assertLog(batch.ids...)
		})
	}
}

// Switching the page off also stops a deletion that waits for the recovery log.
func TestRetentionProjectDeletionStopsWhenSwitchedOff(t *testing.T) {
	b := newBrowserFixture(t)
	triageFlags(t, b, true, true, true)
	triageSignIn(t, b, "archivist", "operator-workspace", "operator")
	seedTriageRequest(t, b, proposalRequestID, "Private orchard", time.Now())
	code := b.csrf(archiveProjectPage)
	changeArchive(t, b, code, "close", proposalRequestID)
	journal := &testProjectJournal{during: func() { triageFlags(t, b, true, true, false) }}
	b.svc.customerDeletionJournal = journal
	v := url.Values{"lang": {"en"}, "csrf_token": {code}, "project": {proposalRequestID}, "action": {"review"}}
	_, page, _ := b.request(http.MethodPost, deleteProjectPath, v, b.site.URL)
	form := workNativeForm(t, page, "requests/delete")
	form.Set("action", "delete")
	if status, _, _ := b.request(http.MethodPost, deleteProjectPath, form, b.site.URL); status < 400 || len(journal.intents) != 1 || len(journal.confirmed) != 0 {
		t.Fatal("the deletion went on", status)
	}
	var kept bool
	if err := b.pool.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM portal_requests WHERE id=$1)`, proposalRequestID).Scan(&kept); err != nil || !kept {
		t.Fatal("the project is gone", err)
	}
}

// Reopening locks a project before its row. A deletion that waits for it must not hold the row
// already, or the database has to break off one of the two.
func TestRetentionProjectDeletionWaitsForReopening(t *testing.T) {
	b := newBrowserFixture(t)
	triageFlags(t, b, true, true, true)
	triageSignIn(t, b, "archivist", "operator-workspace", "operator")
	last := strings.Repeat("Z", len(proposalRequestID))
	seedTriageRequest(t, b, proposalRequestID, "Private orchard", time.Now())
	seedTriageRequest(t, b, last, "Private vineyard", time.Now())
	code := b.csrf(archiveProjectPage)
	changeArchive(t, b, code, "close", proposalRequestID, last)
	v := url.Values{"lang": {"en"}, "csrf_token": {code}, "project": {proposalRequestID, last}, "action": {"review"}}
	_, page, _ := b.request(http.MethodPost, deleteProjectPath, v, b.site.URL)
	form := workNativeForm(t, page, "requests/delete")
	form.Set("action", "delete")

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	owner := migrationDB(t)
	tx := beginFixtureTransaction(ctx, t, owner)
	defer func() { _ = tx.Rollback(ctx) }()
	fixtureExec(t, tx, `SELECT pg_advisory_xact_lock(1869820518,hashtext($1))`, last)
	done := make(chan int, 1)
	go func() {
		status, _, _ := b.request(http.MethodPost, deleteProjectPath, form, b.site.URL)
		done <- status
	}()
	waitForFixtureDatabaseLock(ctx, t, owner, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE $1::integer=ANY(pg_blocking_pids(pid)))`, tx.Conn().PgConn().PID())
	fixtureExec(t, tx, `SET LOCAL lock_timeout='3s'`)
	fixtureExec(t, tx, `SELECT 1 FROM public.portal_requests WHERE id=$1 FOR UPDATE`, last)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if status := <-done; status >= http.StatusBadRequest {
		t.Fatal("the deletion failed after it had waited", status)
	}
	var left int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_requests WHERE id=ANY($1)`, []string{proposalRequestID, last}).Scan(&left); err != nil || left != 0 {
		t.Fatal("projects left after the deletion", left, err)
	}
}

func TestRetentionProjectDeletionFailedConfirmation(t *testing.T) {
	b := newBrowserFixture(t)
	triageFlags(t, b, true, true, true)
	triageSignIn(t, b, "archivist", "operator-workspace", "operator")
	seedTriageRequest(t, b, proposalRequestID, "Private orchard", time.Now())
	code := b.csrf(archiveProjectPage)
	changeArchive(t, b, code, "close", proposalRequestID)
	assertLog := captureProjectDeletions(t, b)
	journal := &testProjectJournal{confirmationErr: errors.New("confirmation unavailable")}
	b.svc.customerDeletionJournal = journal
	v := url.Values{"lang": {"en"}, "csrf_token": {code}, "project": {proposalRequestID}, "action": {"review"}}
	_, page, _ := b.request(http.MethodPost, deleteProjectPath, v, b.site.URL)
	form := workNativeForm(t, page, "requests/delete")
	form.Set("action", "delete")
	status, _, _ := b.request(http.MethodPost, deleteProjectPath, form, b.site.URL)
	if status != http.StatusServiceUnavailable || len(journal.intents) != 1 || len(journal.confirmed) != 1 || journal.intents[0] != journal.confirmed[0] {
		t.Fatal("missing recovery hold", status)
	}
	var gone bool
	if err := b.pool.QueryRow(t.Context(), `SELECT NOT EXISTS(SELECT 1 FROM portal_requests WHERE id=$1)`, proposalRequestID).Scan(&gone); err != nil || !gone {
		t.Fatal("confirmation must follow commit", err)
	}
	assertLog()
}

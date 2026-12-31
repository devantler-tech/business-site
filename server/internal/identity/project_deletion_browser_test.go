package identity

import (
	"context"
	"errors"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

const deleteProjectPath = "/portal/operator/requests/delete"

func TestOperatorInboxProjectDeletionOneDecision(t *testing.T) {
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
	expectText(t, mustPage(t, b, archiveProjectPage+"?lang=en"), "Delete project")
	log := &testProjectJournal{}
	b.svc.customerDeletionJournal = log
	expectText(t, mustPage(t, b, archiveProjectPage+"?lang=da"), "Slet projekt")
	body := mustPage(t, b, "/portal/operator/requests?lang=en&state=closed")
	if strings.Count(body, `form="delete-projects"`) != 2 || strings.Count(body, `id="delete-projects"`) != 1 || strings.Contains(body, "data-delete-dialog") {
		t.Fatal("missing group controls")
	}
	v := url.Values{"lang": {"en"}, "csrf_token": {code}, "project": ids, "action": {"delete"}, "state": {"closed"}, "name": {" Delete 2  projects"}}
	post := func(want int) string {
		t.Helper()
		got, _, header := b.request(http.MethodPost, deleteProjectPath, v, b.site.URL)
		if got != want {
			t.Fatalf("post got %d want %d", got, want)
		}
		if got != http.StatusSeeOther {
			return ""
		}
		return mustPage(t, b, header.Get("Location"))
	}
	review := func() {
		t.Helper()
		text := deletionDialog(t, b, "en", ids...)
		expectText(t, text, `href="/portal/operator/requests?lang=da&amp;state=closed" lang="da"`)
		expectText(t, text, "&lt;b&gt;Old garden&lt;/b&gt;", "Blue workshop", "cannot be undone", "delete 2 projects")
		match := regexp.MustCompile(`name="confirm" value="([a-f0-9]{64})"`).FindStringSubmatch(text)
		if len(match) != 2 || strings.Contains(text, "<b>Old garden</b>") || strings.Contains(text, projectBackupWarning["en"]) {
			t.Fatal("confirmation is not bound to both projects")
		}
		v.Set("confirm", match[1])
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
	result := post(http.StatusSeeOther)
	assertLog()
	expectText(t, result, "2 projects deleted.")
	if len(log.confirmed) != 2 || strings.Contains(result, "Blue workshop") {
		t.Fatal("missing result for both projects")
	}
	var clean bool
	if err := owner.QueryRow(t.Context(), `SELECT NOT EXISTS(SELECT 1 FROM portal_requests)
 AND NOT EXISTS(SELECT 1 FROM portal_project_progress)
 AND (SELECT count(*)=2 FROM portal_operator_audit WHERE action='projects.delete' AND actor_subject='archivist' AND target=ANY($1))`, ids).Scan(&clean); err != nil || !clean {
		t.Fatal("incomplete deletion or missing operator", err)
	}
}

func TestOperatorInboxProjectDeletionOnlyOperator(t *testing.T) {
	b := billingFixture(t)
	fundFixtureOrder(t)
	b.svc.customerDeletionJournal = &testProjectJournal{}
	v := url.Values{"project": {proposalRequestID}, "action": {"delete"}, "csrf_token": {b.csrf("/portal/requests/" + proposalRequestID)}}
	if status, _, _ := b.request(http.MethodPost, deleteProjectPath, v, b.site.URL); status != 403 {
		t.Fatal("customer", status)
	}
	agent := linkFixtureAgent(t, b, nil)
	if status, _, _ := agentRequest(t, b, b.site.Client(), http.MethodPost, deleteProjectPath, fixtureAgentToken(t, b, agent)); status != 401 && status != 403 {
		t.Fatal("agent", status)
	}
	triageSignIn(t, b, "operator", "operator-workspace", "operator")
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_project_archives(request_id,client_id,operator_issuer,operator_subject)
 SELECT id,client_id,'fixture','operator' FROM portal_requests`)
	page := mustPage(t, b, archiveProjectPage+"?lang=en&delete="+proposalRequestID)
	if !regexp.MustCompile(`You can delete it from [0-9]{4}-01-01`).MatchString(page) || strings.Contains(page, "Delete project") {
		t.Fatal("bookkeeping date or deletion control")
	}
}

// cspell:words projekterne
func TestConsentProjectDeletionWithoutJournal(t *testing.T) {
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
			page := deletionDialog(t, b, batch.lang, batch.ids...)
			if strings.Count(page, warning) != 1 {
				t.Fatal("missing backup notice")
			}
			form := deletionForm(t, page)
			assertLog()
			status, _, header := b.request(http.MethodPost, deleteProjectPath, form, b.site.URL)
			if status != http.StatusSeeOther || strings.Contains(mustPage(t, b, header.Get("Location")), warning) {
				t.Fatal("deletion", status)
			}
			var recorded int
			if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_operator_audit WHERE action='projects.delete' AND actor_subject='archivist' AND target=ANY($1)`, batch.ids).Scan(&recorded); err != nil || recorded != len(batch.ids) {
				t.Fatal("missing operator evidence", err)
			}
			assertLog(batch.ids...)
			status, retry, _ := b.request(http.MethodPost, deleteProjectPath, form, b.site.URL)
			if status != http.StatusBadRequest {
				t.Fatal("repeat confirmation", status)
			}
			expectText(t, retry, "/operator/requests?lang="+batch.lang+"&amp;state=closed", auditLabel(batch.lang, "Check the projects again.", "Tjek projekterne igen."))
			assertLog(batch.ids...)
		})
	}
}

// reviewedDeletion closes the projects and returns the form that deletes them.
func reviewedDeletion(t *testing.T, b *browserFixture, projects ...string) url.Values {
	t.Helper()
	triageFlags(t, b, true, true, true)
	triageSignIn(t, b, "archivist", "operator-workspace", "operator")
	for _, id := range projects {
		seedTriageRequest(t, b, id, "Private orchard", time.Now())
	}
	code := b.csrf(archiveProjectPage)
	changeArchive(t, b, code, "close", projects...)
	return deletionForm(t, deletionDialog(t, b, "en", projects...))
}

// deletionDialog opens the closed projects with the question about these.
func deletionDialog(t *testing.T, b *browserFixture, lang string, projects ...string) string {
	t.Helper()
	page := mustPage(t, b, "/portal/operator/requests?"+url.Values{"lang": {lang}, "state": {"closed"}, "delete": projects}.Encode())
	if strings.Count(page, "data-delete-dialog") != 1 {
		t.Fatal("missing dialog")
	}
	return page
}

// deletionForm is the dialog's form with the name typed as asked.
func deletionForm(t *testing.T, page string) url.Values {
	t.Helper()
	form := workNativeForm(t, page, "requests/delete")
	match := regexp.MustCompile(`data-match="([^"]+)"`).FindStringSubmatch(page)
	if len(match) != 2 {
		t.Fatal("the dialog does not ask for a name")
	}
	form.Set("name", html.UnescapeString(match[1]))
	form.Set("action", "delete")
	return form
}

// Switching the page off also stops a deletion that waits for the recovery log.
func TestRetentionProjectDeletionStopsWhenSwitchedOff(t *testing.T) {
	b := newBrowserFixture(t)
	journal := &testProjectJournal{during: func() { triageFlags(t, b, true, true, false) }}
	b.svc.customerDeletionJournal = journal
	form := reviewedDeletion(t, b, proposalRequestID)
	if status, _, _ := b.request(http.MethodPost, deleteProjectPath, form, b.site.URL); status < 400 || len(journal.intents) != 1 || len(journal.confirmed) != 0 {
		t.Fatal("the deletion went on", status)
	}
	var kept bool
	if err := b.pool.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM portal_requests WHERE id=$1)`, proposalRequestID).Scan(&kept); err != nil || !kept {
		t.Fatal("the project is gone", err)
	}
}

// Reopening, or another deletion, locks a project before its row. A deletion that waits for it must
// not hold a row already, or the database has to break off one of the two. That also goes for the
// workspace's other projects, because its pauses can move to one of them.
func TestRetentionProjectDeletionWaitsWithoutHoldingRows(t *testing.T) {
	last := strings.Repeat("Z", len(proposalRequestID))
	for _, selected := range [][]string{{proposalRequestID}, {proposalRequestID, last}} {
		b := newBrowserFixture(t)
		form := reviewedDeletion(t, b, selected...)
		if len(selected) == 1 {
			seedTriageRequest(t, b, last, "Private vineyard", time.Now())
		}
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
		fixtureExec(t, tx, `SELECT 1 FROM public.portal_requests FOR UPDATE`)
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if status := <-done; status >= http.StatusBadRequest {
			t.Fatal("the deletion failed after it had waited", status)
		}
		var left int
		if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_requests`).Scan(&left); err != nil || left != 2-len(selected) {
			t.Fatal("projects left after the deletion", left, err)
		}
	}
}

func TestRetentionProjectDeletionFailedConfirmation(t *testing.T) {
	b := newBrowserFixture(t)
	assertLog := captureProjectDeletions(t, b)
	journal := &testProjectJournal{confirmationErr: errors.New("confirmation unavailable")}
	b.svc.customerDeletionJournal = journal
	form := reviewedDeletion(t, b, proposalRequestID)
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

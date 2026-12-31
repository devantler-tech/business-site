package identity

// cspell:words sikkerhedskopier kopi gemmer ældre gendannet

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

const purgeWorkspaceReview = "/portal/operator/customers?view=purge-confirm&workspace=closed-bakery&lang="

var projectBackupWarning = map[string]string{
	"en": "Backups keep a copy for up to 21 days. If an older backup is ever restored, delete the project again.",
	"da": "Sikkerhedskopier gemmer en kopi i op til 21 dage. Hvis en ældre kopi bliver gendannet, skal projektet slettes igen.",
}

func closedWorkspaceWithProject(t *testing.T) *browserFixture {
	t.Helper()
	b := newOperatorBrowserFixture(t)
	triageFlags(t, b, true, true, true)
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_workspaces(id) VALUES('closed-bakery');
 INSERT INTO portal_workspace_settings(workspace_id,closed_at) VALUES('closed-bakery','2026-03-01 10:00:00Z');
 INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
 VALUES(repeat('X',26),'closed-bakery',repeat('X',26),'other','Fictional library','Fictional request');
 INSERT INTO portal_project_archives(request_id,client_id,operator_issuer,operator_subject)
 SELECT id,client_id,'fixture','operator' FROM portal_requests`)
	return b
}

func TestOperatorInboxProjectDeletionClosedWorkspace(t *testing.T) {
	b := closedWorkspaceWithProject(t)
	log := &testProjectJournal{}
	b.svc.customerDeletionJournal = log
	var fingerprint string
	for _, lang := range []string{"en", "da"} {
		body := mustPage(t, b, purgeWorkspaceReview+lang)
		if strings.Contains(body, projectBackupWarning[lang]) {
			t.Fatal("a connected recovery log still showed the backup warning", lang)
		}
		match := regexp.MustCompile(`name="projects" value="([0-9a-f]{64})"`).FindStringSubmatch(body)
		if !strings.Contains(body, "Fictional library") || len(match) != 2 {
			t.Fatal("missing confirmation for the archived project", lang)
		}
		fingerprint = match[1]
	}
	form := url.Values{"workspace": {"closed-bakery"}, "confirm": {"closed-bakery"}, "reason": {"test"},
		"closed": {"2026-03-01T10:00:00Z"}, "csrf_token": {b.csrf("/portal/operator/customers")}}
	post := func() int {
		status, _ := managementNativeRequest(b, "/portal/operator/customers/purge?lang=en", form)
		return status
	}
	if post() != http.StatusBadRequest || len(log.intents) != 0 {
		t.Fatal("confirmation omitted the project")
	}
	form.Set("projects", fingerprint)
	if status := post(); status != http.StatusSeeOther || len(log.intents) != 1 || len(log.confirmed) != 1 || log.confirmed[0] != log.intents[0] {
		t.Fatalf("workspace deletion or journal failed: %d %d %d", status, len(log.intents), len(log.confirmed))
	}
	var gone bool
	if err := b.pool.QueryRow(t.Context(), `SELECT NOT EXISTS(SELECT 1 FROM portal_workspaces WHERE id='closed-bakery')
 AND NOT EXISTS(SELECT 1 FROM portal_requests WHERE client_id='closed-bakery')`).Scan(&gone); err != nil || !gone {
		t.Fatal("closed workspace retained", err)
	}
}

func TestRetentionProjectDeletionWorkspaceWithoutJournal(t *testing.T) {
	b := closedWorkspaceWithProject(t)
	assertLog := captureProjectDeletions(t, b)
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_workspaces(id) VALUES('empty-bakery');
 INSERT INTO portal_workspace_settings(workspace_id,closed_at) VALUES('empty-bakery','2026-03-01 10:00:00Z')`)
	for lang, warning := range projectBackupWarning {
		page := mustPage(t, b, purgeWorkspaceReview+lang)
		if strings.Count(page, warning) != 1 || !strings.Contains(page, "Fictional library") || !strings.Contains(page, `name="confirm"`) {
			t.Fatalf("%s: missing project, warning or confirmation", lang)
		}
		empty := strings.Replace(purgeWorkspaceReview, "closed-bakery", "empty-bakery", 1)
		if strings.Contains(mustPage(t, b, empty+lang), warning) {
			t.Fatalf("%s: a workspace with no project showed a project warning", lang)
		}
	}
	if status := submitWorkspacePurge(t, b); status != http.StatusSeeOther {
		t.Fatalf("confirmed deletion without a recovery log: %d", status)
	}
	id := strings.Repeat("X", 26)
	var deleted bool
	err := b.pool.QueryRow(t.Context(), `SELECT NOT EXISTS(SELECT 1 FROM portal_workspaces WHERE id='closed-bakery')
 AND NOT EXISTS(SELECT 1 FROM portal_requests WHERE id=$1)
 AND EXISTS(SELECT 1 FROM portal_workspaces WHERE id='empty-bakery')
 AND EXISTS(SELECT 1 FROM portal_operator_audit WHERE action='projects.delete'
   AND outcome='allowed' AND target=$1 AND actor_subject=$2)`, id, operatorSubject).Scan(&deleted)
	if err != nil || !deleted {
		t.Fatalf("workspace, project or operator audit did not match the confirmation: %v", err)
	}
	assertLog(id)
}

func TestRetentionProjectDeletionWorkspaceFailedIntent(t *testing.T) {
	b := closedWorkspaceWithProject(t)
	assertLog := captureProjectDeletions(t, b)
	log := &testProjectJournal{intentErr: errors.New("fictional recovery log unavailable")}
	b.svc.customerDeletionJournal = log
	if status := submitWorkspacePurge(t, b); status != http.StatusServiceUnavailable || len(log.intents) != 1 || len(log.confirmed) != 0 {
		t.Fatalf("intent failure: status %d, attempts %d, confirmations %d", status, len(log.intents), len(log.confirmed))
	}
	var kept bool
	err := b.pool.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM portal_workspaces w
 JOIN portal_workspace_settings s ON s.workspace_id=w.id AND s.closed_at IS NOT NULL
 JOIN portal_requests r ON r.client_id=w.id JOIN portal_project_archives a ON a.request_id=r.id
 WHERE w.id='closed-bakery' AND r.id=repeat('X',26))
 AND NOT EXISTS(SELECT 1 FROM portal_operator_audit WHERE action='projects.delete' AND outcome='allowed')`).Scan(&kept)
	if err != nil || !kept {
		t.Fatalf("failed intent did not roll back the entire workspace purge: %v", err)
	}
	assertLog()
}

func submitWorkspacePurge(t *testing.T, b *browserFixture) int {
	t.Helper()
	form := workNativeForm(t, mustPage(t, b, purgeWorkspaceReview+"en"), "purge[?]lang=en")
	form.Set("confirm", "closed-bakery")
	form.Set("reason", "test")
	status, _ := managementNativeRequest(b, customerWorkspacePath+"/purge?lang=en", form)
	return status
}

func TestOperatorInboxProjectDeletionExpiredQuote(t *testing.T) {
	b := proposalFixture(t)
	owner := migrationDB(t)
	ctx := t.Context()
	const workspace = "private-client-key"
	seedAppointmentWorkspaces(t, b.pool, workspace)
	form := serviceProposalForm(t, b, proposalServiceAppointment)
	form.Set("appointment_minutes", "30")
	saveFixtureProposal(t, b, form)
	p := deletionActor(t, owner)
	fixtureExec(t, owner, `INSERT INTO portal_workspace_settings(workspace_id,closed_at)
 VALUES('private-client-key','2026-03-01 10:00:00Z');
 INSERT INTO portal_project_archives(request_id,client_id,operator_issuer,operator_subject)
 SELECT id,client_id,'fixture','operator' FROM portal_requests;
 INSERT INTO portal_appointment_reservations(id,client_id,quote_request_id,quote_version,quote_sha256)
 SELECT repeat('A',26),client_id,request_id,version,content_sha256 FROM portal_proposals;
 INSERT INTO portal_appointment_revisions(reservation_id,client_id,revision,starts_at,ends_at,held_until,recorded_at)
 SELECT id,client_id,1,now()+interval '1 day',now()+interval '1 day 30 minutes',now()+interval '1 hour',now()-interval '2 hours'
 FROM portal_appointment_reservations`)
	directory := &browser{foundation: b.svc}
	check := func(want string) {
		t.Helper()
		rows, err := directory.closedWorkspaces(ctx, workspace, "", nil, 1, 0)
		if err != nil || len(rows) != 1 || rows[0].PurgeState != want {
			t.Fatalf("expected %s in closed directory: %v, %v", want, rows, err)
		}
	}
	check("records")
	deletionState(t, p, b.pool, "booking")
	fixtureExec(t, owner, `UPDATE portal_appointment_revisions SET held_until=now()-interval '1 hour'`)
	fixtureExec(t, owner, `DELETE FROM portal_project_archives`)
	check("eligible")
	token := deletionState(t, p, b.pool, "eligible")
	tx := beginFixtureTransaction(ctx, t, b.pool)
	if err := p.delete(ctx, tx, token); err != nil {
		t.Fatal(err)
	}
	var purged bool
	err := tx.QueryRow(ctx, `SELECT public.portal_purge_closed_workspace($1,'2026-03-01 10:00:00Z',$2,$3,'test')`, workspace, p.Issuer, p.Subject).Scan(&purged)
	if err != nil || !purged {
		t.Fatal("expired quote still blocks the owner function", err)
	}
}

// An older closed customer may have requests without a separate archive
// record. The review still binds every request to its snapshot.
func TestRetentionProjectDeletionLegacyWorkspace(t *testing.T) {
	b := closedWorkspaceWithProject(t)
	assertLog := captureProjectDeletions(t, b)
	fixtureExec(t, migrationDB(t), `DELETE FROM portal_project_archives`)
	expectText(t, mustPage(t, b, purgeWorkspaceReview+"en"), projectBackupWarning["en"], "Fictional library")
	if status := submitWorkspacePurge(t, b); status != http.StatusSeeOther {
		t.Fatal(status)
	}
	assertLog(strings.Repeat("X", 26))
}

// The same customer can also have closed one of the projects since then.
func TestRetentionProjectDeletionWorkspaceWithBothKinds(t *testing.T) {
	b := closedWorkspaceWithProject(t)
	assertLog := captureProjectDeletions(t, b)
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
 VALUES(repeat('Y',26),'closed-bakery',repeat('Y',26),'other','Fictional kiosk','Fictional request')`)
	expectText(t, mustPage(t, b, purgeWorkspaceReview+"en"), "Fictional library", "Fictional kiosk", `name="confirm"`)
	if status := submitWorkspacePurge(t, b); status != http.StatusSeeOther {
		t.Fatal(status)
	}
	var gone bool
	if err := b.pool.QueryRow(t.Context(), `SELECT NOT EXISTS(SELECT 1 FROM portal_workspaces WHERE id='closed-bakery')
 AND NOT EXISTS(SELECT 1 FROM portal_requests)`).Scan(&gone); err != nil || !gone {
		t.Fatal("the workspace or a project is left", err)
	}
	assertLog(strings.Repeat("Y", 26), strings.Repeat("X", 26))
}

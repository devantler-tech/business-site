package identity

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// A page may be opened while the operator who needs that page holds the
// last other pool connection. It needs no row locks or advisory locks.
func TestRetentionProjectDeletionReadOnlyReview(t *testing.T) {
	b, owner, p := archivedProject(t)
	ctx := t.Context()
	writer := beginFixtureTransaction(ctx, t, owner)
	fixtureExec(t, writer, `SELECT pg_advisory_xact_lock(1869820518,hashtext(id)) FROM portal_requests FOR UPDATE`)
	reader := beginFixtureTransaction(ctx, t, b.pool)
	fixtureExec(t, reader, `SET TRANSACTION READ ONLY; SET LOCAL lock_timeout='200ms'`)
	actor := Principal{issuer: p.Issuer, subject: p.Subject, membershipIncarnation: p.Incarnation}
	page := &browser{foundation: b.svc}
	for _, workspace := range []string{"", p.Workspace} {
		rows, token, err := page.inspectProjects(ctx, reader, actor, []string{p.Request}, workspace)
		if err != nil || len(rows) != 1 || token == "" {
			t.Fatal("review waited for a writer", err)
		}
	}
}

func TestRetentionProjectDeletionSiblingLocks(t *testing.T) {
	b, owner, p := archivedProject(t)
	fixtureExec(t, owner, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
 VALUES(repeat('Z',26),$1,repeat('Z',26),'other','Orchard','Fictional sibling')`, p.Workspace)
	token := deletionState(t, p, b.pool, "eligible")
	tx := beginFixtureTransaction(t.Context(), t, b.pool)
	if err := p.delete(t.Context(), tx, token); err != nil {
		t.Fatal(err)
	}
	var free bool
	if err := owner.QueryRow(t.Context(), `SELECT pg_try_advisory_xact_lock(1869820518,hashtext(repeat('Z',26)))`).Scan(&free); err != nil || free {
		t.Fatal("deletion did not take sibling lock", err)
	}
}

func TestRetentionProjectDeletionWorkspaceChanges(t *testing.T) {
	for _, mixed := range []bool{false, true} {
		b := closedWorkspaceWithProject(t)
		owner := migrationDB(t)
		if !mixed {
			fixtureExec(t, owner, `DELETE FROM portal_project_archives`)
		}
		fixtureExec(t, owner, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
 VALUES(repeat('K',26),'closed-bakery',repeat('K',26),'other','Kiosk','Fictional request')`)
		form := workNativeForm(t, mustPage(t, b, purgeWorkspaceReview+"en"), "purge[?]lang=en")
		form.Set("confirm", "closed-bakery")
		form.Set("reason", "test")
		fixtureExec(t, owner, `INSERT INTO portal_project_progress(request_id,client_id,revision,submission_key,stage,operator_issuer,operator_subject)
 VALUES(repeat('K',26),'closed-bakery',1,$1,'awaiting-input','fixture','operator')`, secret())
		if status, _ := managementNativeRequest(b, customerWorkspacePath+"/purge?lang=en", form); status != http.StatusBadRequest {
			t.Errorf("mixed %t: stale review returned %d", mixed, status)
		}
	}
}

func TestRetentionProjectDeletionWorkspaceSetting(t *testing.T) {
	b := closedWorkspaceWithProject(t)
	journal := &testProjectJournal{during: func() { triageFlags(t, b, true, false, true) }}
	b.svc.customerDeletionJournal = journal
	if status := submitWorkspacePurge(t, b); status < 400 || len(journal.intents) != 1 || len(journal.confirmed) != 0 {
		t.Fatalf("workspace committed after requests paused: %d", status)
	}
}

// A deletion can win after the page reads the project but before the
// action panel looks up the current inventory.
func TestRetentionProjectDeletionDuringDetailRead(t *testing.T) {
	b, _, p := archivedProject(t)
	ctx := t.Context()
	closed := time.Now()
	page := triagePageData{Requests: []projectRequest{{ID: p.Request, Closed: &closed}}}
	err := pgx.BeginFunc(ctx, b.pool, func(tx pgx.Tx) error { return p.delete(ctx, tx, deletionState(t, p, tx, "eligible")) })
	if err != nil {
		t.Fatal(err)
	}
	actor := Principal{issuer: p.Issuer, subject: p.Subject, membershipIncarnation: p.Incarnation}
	view := &browser{foundation: b.svc}
	if err = view.loadProjectActions(ctx, actor, &page); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("expected a missing project, got %v", err)
	}
}

package identity

import (
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestSuggestionLeaseStorageApplicationDeletion(t *testing.T) {
	r, p, a := fileChoiceFixture(t)
	app, build := beginApplicationSuggestion(t, r, p, a)
	releaseApplicationPreview(t, r, build)
	op := r.operator
	actor := ProjectRemoval{Request: app.Request, Workspace: operatorWorkspace, Issuer: op.issuer, Subject: op.subject, Incarnation: op.membershipIncarnation}
	// An automatic preview still needs to be published before it is final.
	// Try archiving the project, then roll back the end of company hosting.
	const lastMonth = `INSERT INTO portal_order_ends(order_id,last_month,source)
 SELECT o.id,` + currentFixtureBillingMonth + `,'stripe' FROM portal_orders o`
	trial(t, r.owner, func(tx pgx.Tx) {
		fixtureExec(t, tx, lastMonth)
		var reason string
		if err := tx.QueryRow(t.Context(), `SELECT public.portal_project_close_reason($1)`, app.Request).Scan(&reason); err != nil || reason != "work" {
			t.Fatal("unpublished automatic change did not block closure", reason, err)
		}
		fixtureExec(t, tx, `INSERT INTO portal_project_archives(request_id,client_id,operator_issuer,operator_subject)
 VALUES($1,$2,'fixture','operator')`, app.Request, operatorWorkspace)
		deletionState(t, actor, tx, "work")
	})
	publish := r.claim(t)
	if publish == nil || publish.Suggestion == nil || !publish.Suggestion.Automatic {
		t.Fatal("missing company publication")
	}
	publishSuggestion(t, r, publish)
	fixtureExec(t, r.owner, lastMonth)
	checkSuggestionArchive(t, r, app.Request, "closed")
	// No website is recorded, so nothing is left to wait for.
	deletionState(t, actor, r.pool, "eligible")
	// Restore the funding conditions in the fixture. Even an otherwise valid
	// file cannot silently renew permission after the project is reopened.
	fixtureExec(t, r.owner, `DELETE FROM portal_order_ends`)
	checkSuggestionArchive(t, r, app.Request, "reopened")
	registerChoices(t, r, a)
	panel := readChoices(t, r, p, app.Request)
	if panel.Enabled || panel.Automatic || panel.AutoPaused || panel.Paid || len(panel.Items) != 1 || panel.Items[0].State != "live" {
		t.Fatal("unchanged registration restored permission or lost the published change")
	}
	// The hosted period and the subsequent collection window have both passed.
	fixtureExec(t, r.owner, `UPDATE portal_project_handoffs SET verified_at=now()-interval '90 days';
 INSERT INTO portal_order_ends(order_id,last_month,source)
 SELECT id,date_trunc('month',now())-interval '4 months','stripe' FROM portal_orders`)
	checkSuggestionArchive(t, r, app.Request, "closed")
	token := deletionState(t, actor, r.pool, "eligible")
	ctx := t.Context()
	if err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error { return actor.delete(ctx, tx, token) }); err != nil {
		t.Fatal(err)
	}
	var kept bool
	if err := r.owner.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM portal_suggestion_events)
 OR EXISTS (SELECT 1 FROM portal_work_notices) OR EXISTS (SELECT 1 FROM portal_work_events)
 OR EXISTS (SELECT 1 FROM portal_requests)`).Scan(&kept); err != nil || kept {
		t.Fatal("company registration left work, approvals or notices", err)
	}
}

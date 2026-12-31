package identity

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
)

func suggestionWorkCount(t *testing.T, db queryRower, id string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(t.Context(), `SELECT coalesce((counts->>'work')::integer,0) FROM public.portal_project_snapshot($1)`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Model restored history. The ordinary child already has a closure and
// the company has no outstanding bill or service. Each live state must
// independently stop both operations, including a direct delete call.
func TestSuggestionLeaseStorageDeletion(t *testing.T) {
	b := internalOrderFixture(t, operatorWorkspace)
	db := migrationDB(t)
	fixtureExec(t, db, `INSERT INTO portal_internal_funding_workspaces(workspace_id) VALUES('devantler-tech')`)
	feature, _ := placePaceOrder(t, b, "internal")
	actor := deletionActor(t, db)
	fixtureExec(t, db, `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject)
 SELECT id,client_id,'fixture','operator' FROM portal_requests WHERE id IN ($1,$2)`, actor.Request, feature)
	fixtureExec(t, db, `INSERT INTO portal_order_ends(order_id,last_month,source)
 SELECT id,date_trunc('month',now() AT TIME ZONE 'Europe/Copenhagen')::date,'stripe' FROM portal_orders WHERE request_id=$1`, actor.Request)
	fixtureExec(t, db, `INSERT INTO portal_order_completions(order_id,operator_issuer,operator_subject)
 SELECT id,'fixture','operator' FROM portal_orders WHERE request_id=$1`, actor.Request)
	ctx := t.Context()
	blocked := func(tx pgx.Tx) {
		t.Helper()
		var got string
		args := []any{actor.Request, actor.Issuer, actor.Subject, actor.Incarnation}
		if err := tx.QueryRow(ctx, `SELECT public.portal_archive_project($1,$2,$3,$4,false)`, args...).Scan(&got); err != nil || got != "work" {
			t.Fatal("closure did not find work", got, err)
		}
		fixtureExec(t, tx, `INSERT INTO portal_project_archives(request_id,client_id,operator_issuer,operator_subject)
 VALUES($1,$2,'fixture','operator')`, actor.Request, actor.Workspace)
		deletionState(t, actor, tx, "work")
		if err := tx.QueryRow(ctx, `SELECT public.portal_delete_project($1,$2,$3,$4,'stale')`, args...).Scan(&got); err != nil || got != "work" {
			t.Fatal("deletion did not find work", got, err)
		}
	}
	parent := suggestionWorkCount(t, db, actor.Request)
	child := suggestionWorkCount(t, db, feature)
	fixtureExec(t, db, `INSERT INTO portal_suggestion_events(project,client_id,feature,state) VALUES($1,$2,$3,'build')`, actor.Request, actor.Workspace, feature)
	if suggestionWorkCount(t, db, actor.Request) != parent+1 || suggestionWorkCount(t, db, feature) != child+1 {
		t.Fatal("missing work in the project or feature inventory")
	}
	trial(t, db, blocked)
	fixtureExec(t, db, `WITH paused AS (
 INSERT INTO portal_work_events(request_id,client_id,fence,submission_key,kind) VALUES($3,$2,1,$4,'paused') RETURNING seq)
 INSERT INTO portal_suggestion_events(project,client_id,feature,state,idea,preview,work_event)
 SELECT $1,$2,$3,'ready','menu','{}',seq FROM paused`, actor.Request, actor.Workspace, feature, secret())
	trial(t, db, blocked)
	// Deleting a linked receipt alone must not erase a suggestion.
	trial(t, db, func(tx pgx.Tx) {
		fixtureExec(t, tx, `SET CONSTRAINTS ALL IMMEDIATE`)
		_, err := tx.Exec(ctx, `DELETE FROM portal_work_events WHERE request_id=$1`, feature)
		refused(t, "23503", "lost suggestion through a receipt", err)
	})
	trial(t, db, func(tx pgx.Tx) {
		fixtureExec(t, tx, `INSERT INTO portal_suggestion_events(project,client_id,feature,state) VALUES($1,$2,$3,'accepted')`, actor.Request, actor.Workspace, feature)
		blocked(tx)
	})
	// The unanswered preview stops counting once hosting is over.
	fixtureExec(t, db, `ALTER TABLE portal_order_ends DISABLE TRIGGER USER;
 UPDATE portal_order_ends SET last_month=last_month-interval '2 months';
 ALTER TABLE portal_order_ends ENABLE TRIGGER USER`)
	trial(t, db, func(tx pgx.Tx) {
		var got string
		if err := tx.QueryRow(ctx, `SELECT public.portal_project_close_reason($1)`, actor.Request).Scan(&got); err != nil || got != "" {
			t.Fatal("an ended service kept the project open", got, err)
		}
	})
	fixtureExec(t, db, `INSERT INTO portal_suggestion_events(project,client_id,feature,state) VALUES($1,$2,$3,'refused')`, actor.Request, actor.Workspace, feature)
	// A restored link to a sibling cannot authorize deleting its history.
	trial(t, db, func(tx pgx.Tx) {
		fixtureExec(t, tx, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
 VALUES($1,$2,$1,'website','Other menu','Fictional sibling')`, otherFixtureRequest, actor.Workspace)
		fixtureExec(t, tx, `UPDATE portal_work_events SET request_id=$1 WHERE request_id=$2`, otherFixtureRequest, feature)
		blocked(tx)
	})
	var got string
	if err := b.pool.QueryRow(ctx, `SELECT public.portal_archive_project($1,$2,$3,$4,false)`, actor.Request, actor.Issuer, actor.Subject, actor.Incarnation).Scan(&got); err != nil || got != "closed" {
		t.Fatal("refusal still blocked closure", got, err)
	}
	remove := func(token string) error {
		return pgx.BeginFunc(ctx, b.pool, func(tx pgx.Tx) error { return actor.delete(ctx, tx, token) })
	}
	token := deletionState(t, actor, b.pool, "eligible")
	fixtureExec(t, db, `UPDATE portal_suggestion_events SET reason='Fictional correction' WHERE state='refused'`)
	if err := remove(token); !errors.Is(err, errOperatorInput) {
		t.Fatal("stale confirmation survived a suggestion edit", err)
	}
	if err := remove(deletionState(t, actor, b.pool, "eligible")); err != nil {
		t.Fatal(err)
	}
	var kept bool
	if err := db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM portal_suggestion_events) OR EXISTS(SELECT 1 FROM portal_requests)`).Scan(&kept); err != nil || kept {
		t.Fatal("retained company project or suggestion", err)
	}
}

package identity

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestWorkQueueRevisionTracksCommittedChanges(t *testing.T) {
	pool := fixtureDB(t)
	ctx := t.Context()
	start := fixtureQueueRevision(ctx, t, pool)
	tx := beginFixtureTransaction(ctx, t, pool)
	if _, err := tx.Exec(ctx, `INSERT INTO portal_memberships(issuer,subject,client_id,role) VALUES
 ('https://broker.example.test','revision-client','revision-workspace','client')`); err != nil {
		t.Fatal(err)
	}
	if fixtureQueueRevision(ctx, t, tx) != start {
		t.Fatal("the change was recorded before its transaction reached commit")
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	// One write changes membership and its history. It advances the revision once.
	if got := fixtureQueueRevision(ctx, t, pool); got != start+1 {
		t.Fatalf("one transaction left revision %d, expected %d", got, start+1)
	}
	tx = beginFixtureTransaction(ctx, t, pool)
	if _, err := tx.Exec(ctx, `UPDATE portal_memberships SET revoked=true WHERE subject='revision-client'`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if got := fixtureQueueRevision(ctx, t, pool); got != start+1 {
		t.Fatal("an aborted change advanced the software queue revision")
	}
	_, err := pool.Exec(ctx, `UPDATE portal_work_queue_revision SET revision=0`)
	var databaseError *pgconn.PgError
	if !errors.As(err, &databaseError) || databaseError.Code != "42501" {
		t.Fatalf("the runtime role could reset the software queue revision: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT revision FROM portal_work_queue_revision WHERE singleton FOR SHARE`).Scan(new(int64)); !errors.As(err, &databaseError) || databaseError.Code != "42501" {
		t.Fatalf("the runtime role acquired a row lock outside the restricted function: %v", err)
	}
}

func TestWorkQueueRevisionTracksPaceFundingChanges(t *testing.T) {
	b, _, order := paidPaceFixture(t)
	owner := migrationDB(t)
	fixtureExec(t, owner, `UPDATE portal_orders SET collection='card' WHERE id=$1`, order)
	fixtureExec(t, owner, `INSERT INTO portal_order_ends(order_id,last_month,source) VALUES($1,'2026-03-01','stripe')`, order)
	fixtureExec(t, owner, `INSERT INTO portal_workspaces(id) VALUES('devantler-tech') ON CONFLICT DO NOTHING`)
	ctx := t.Context()
	for _, change := range []struct {
		name, statement string
		args            []any
	}{
		{"confirmed card cancellation", `INSERT INTO portal_card_cancellations(subscription_id,order_id,cancel_at)
 VALUES('sub_pace_revision_fixture',$1,statement_timestamp())`, []any{order}},
		{"company funding grant", `INSERT INTO portal_internal_funding_workspaces(workspace_id) VALUES('devantler-tech')`, nil},
		{"removed company funding grant", `DELETE FROM portal_internal_funding_workspaces WHERE workspace_id='devantler-tech'`, nil},
	} {
		t.Run(change.name, func(t *testing.T) {
			before := fixtureQueueRevision(ctx, t, b.pool)
			tx := beginFixtureTransaction(ctx, t, owner)
			fixtureExec(t, tx, change.statement, change.args...)
			if got := fixtureQueueRevision(ctx, t, tx); got != before {
				t.Fatalf("the funding change was visible before commit: revision %d, want %d", got, before)
			}
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if got := fixtureQueueRevision(ctx, t, b.pool); got != before+1 {
				t.Fatalf("the committed funding change left revision %d, want %d", got, before+1)
			}
		})
	}
}

func TestDistinctWorkQueueWritersWaitOnlyAtCommit(t *testing.T) {
	pool := fixtureDB(t)
	migrator := migrationDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	holder := beginFixtureTransaction(ctx, t, pool)
	firstRevision := fixtureQueueRevision(ctx, t, holder)
	var locked bool
	if err := holder.QueryRow(ctx, `SELECT public.portal_lock_work_queue_revision($1)`, firstRevision).Scan(&locked); err != nil || !locked {
		t.Fatal("runtime could not hold the current queue revision", err)
	}

	first := beginFixtureTransaction(ctx, t, pool)
	id := secret()
	if _, err := first.Exec(ctx, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
 VALUES($1,'revision-workspace',$1,'website','Queue revision fixture','Fictional request')`, id); err != nil {
		t.Fatal("the revision lock blocked a request write before commit", err)
	}
	second := beginFixtureTransaction(ctx, t, pool)
	if _, err := second.Exec(ctx, `INSERT INTO portal_memberships(issuer,subject,client_id,role) VALUES
 ('https://broker.example.test','revision-other-client','revision-other-workspace','client')`); err != nil {
		t.Fatal("the revision lock blocked a membership write before commit", err)
	}
	pids := []uint32{first.Conn().PgConn().PID(), second.Conn().PgConn().PID()}
	done := make(chan error, 2)
	go func() { done <- first.Commit(ctx) }()
	go func() { done <- second.Commit(ctx) }()
	waitForFixtureDatabaseLock(ctx, t, migrator,
		`SELECT count(DISTINCT pid)=2 FROM pg_locks WHERE pid=ANY($1::integer[]) AND NOT granted`, pids)
	if fixtureQueueRevision(ctx, t, holder) != firstRevision {
		t.Fatal("the locked revision changed before either commit")
	}
	if err := holder.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal("the deferred commit failed after release", err)
		}
	}
	if got := fixtureQueueRevision(ctx, t, pool); got != firstRevision+2 {
		t.Fatalf("two committed writers left revision %d, expected %d", got, firstRevision+2)
	}
	if err := pool.QueryRow(ctx, `SELECT public.portal_lock_work_queue_revision($1)`, firstRevision).Scan(&locked); err != nil || locked {
		t.Fatalf("an old queue revision was accepted: locked=%t error=%v", locked, err)
	}
}

// recordsQueueRevision reads the actual installed recorder and requires all row
// change events (1 | 4 | 8 | 16), deferred execution, an enabled trigger and no
// column list: PostgreSQL keeps `UPDATE OF col` in tgattr, not tgtype.
const recordsQueueRevision = `t.tgfoid='public.portal_record_work_queue_revision()'::regprocedure
 AND t.tgtype=29 AND t.tgdeferrable AND t.tginitdeferred AND t.tgenabled='O' AND t.tgqual IS NULL AND t.tgattr=''::int2vector`

func TestWorkQueueRevisionCoversEligibilityWriters(t *testing.T) {
	pool := fixtureDB(t)
	var installed []string
	err := pool.QueryRow(t.Context(), `SELECT array_agg(c.relname::text ORDER BY c.relname::text COLLATE "C")
 FROM pg_trigger t JOIN pg_class c ON c.oid=t.tgrelid
 WHERE c.relnamespace='public'::regnamespace AND `+recordsQueueRevision).Scan(&installed)
	required := []string{
		"portal_addon_ends", "portal_addon_removals", "portal_card_cancellations", "portal_charge_reversals",
		"portal_company_stripe_checkouts", "portal_company_stripe_invoices",
		"portal_delivery_answers", "portal_delivery_checks",
		"portal_earlier_card_cancellations", "portal_earlier_order_ends",
		"portal_hosting_period_heads", "portal_hosting_period_revisions", "portal_internal_funding_workspaces",
		"portal_mail_deliveries", "portal_mail_outbox", "portal_maintenance_authorizations", "portal_maintenance_revocations",
		"portal_membership_transitions", "portal_memberships",
		"portal_order_addons", "portal_order_charges", "portal_order_completions", "portal_order_ends", "portal_order_withdrawals",
		"portal_orders", "portal_pace_agreements", "portal_pace_notice_receipts", "portal_pace_releases", "portal_pace_withdrawals",
		"portal_project_archives", "portal_project_handoffs", "portal_proposal_acceptances", "portal_proposal_visibility", "portal_proposals",
		"portal_question_drafts", "portal_question_reviews",
		"portal_request_closures", "portal_request_revisions", "portal_requests", "portal_suggestion_events",
		"portal_work_approvals", "portal_work_current", "portal_work_events", "portal_work_pauses", "portal_work_replies", "portal_work_revocations",
		"portal_work_targets", "portal_workspace_archives", "portal_workspace_settings",
	}
	if err != nil || !slices.Equal(required, installed) {
		t.Fatalf("the software queue revision missed an eligibility writer: installed=%v error=%v", installed, err)
	}
}

func TestWorkQueueRevisionLockRejectsAnOverlappingCommit(t *testing.T) {
	pool := fixtureDB(t)
	migrator := migrationDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	previous := fixtureQueueRevision(ctx, t, pool)
	writer := beginFixtureTransaction(ctx, t, pool)
	if _, err := writer.Exec(ctx, `SET CONSTRAINTS ALL IMMEDIATE;
 INSERT INTO portal_memberships(issuer,subject,client_id,role) VALUES
 ('https://broker.example.test','newer-committed-client','revision-workspace','client')`); err != nil {
		t.Fatal("hold an uncommitted evidence write", err)
	}

	reader := beginFixtureTransaction(ctx, t, pool)
	pid := reader.Conn().PgConn().PID()
	type result struct {
		locked bool
		err    error
	}
	done := make(chan result, 1)
	go func() {
		var got result
		got.err = reader.QueryRow(ctx, `SELECT public.portal_lock_work_queue_revision($1)`, previous).Scan(&got.locked)
		done <- got
	}()
	waitForFixtureDatabaseLock(ctx, t, migrator,
		`SELECT EXISTS(SELECT 1 FROM pg_locks WHERE pid=$1 AND NOT granted)`, pid)
	if err := writer.Commit(ctx); err != nil {
		t.Fatal("commit the overlapping evidence write", err)
	}
	select {
	case got := <-done:
		if got.err != nil || got.locked {
			t.Fatalf("the lookup accepted an obsolete revision after waiting: %+v", got)
		}
	case <-ctx.Done():
		t.Fatal("the revision lookup did not finish after the writer committed")
	}
}

func fixtureQueueRevision(ctx context.Context, t *testing.T, source queryRower) int64 {
	t.Helper()
	var revision int64
	if err := source.QueryRow(ctx, `SELECT revision FROM portal_work_queue_revision`).Scan(&revision); err != nil {
		t.Fatal("read the software queue revision", err)
	}
	return revision
}

// uncoveredWorkSources follows the installed lease guards and the queue's calls through
// every function they call and returns the tables they read whose changes advance no
// revision.
func uncoveredWorkSources(ctx context.Context, t *testing.T, db queryRower) []string {
	t.Helper()
	var missing []string
	seen := map[string]bool{"portal_work_lease_slot": true, "portal_work_leases": true, "portal_work_queue_revision": true}
	named := regexp.MustCompile(`public\.(portal_\w+)`)
	var follow func(string)
	follow = func(name string) {
		if seen[name] {
			return
		}
		seen[name] = true
		var source *string
		var covered bool
		if err := db.QueryRow(ctx, `SELECT (SELECT string_agg(p.prosrc,' ') FROM pg_proc p WHERE p.proname=$1 AND p.pronamespace='public'::regnamespace),
 EXISTS(SELECT 1 FROM pg_trigger t JOIN pg_class c ON c.oid=t.tgrelid WHERE c.relname=$1 AND c.relnamespace='public'::regnamespace AND `+recordsQueueRevision+`)`, name).Scan(&source, &covered); err != nil {
			t.Fatal("read the installed lease guards", err)
		}
		if source == nil {
			if !covered {
				missing = append(missing, name)
			}
			return
		}
		for _, match := range named.FindAllStringSubmatch(*source, -1) {
			follow(match[1])
		}
	}
	for _, function := range append(workQueueCallNames(), workLeaseFunctions...) {
		follow(named.FindStringSubmatch(function)[1])
	}
	slices.Sort(missing)
	return missing
}

// A source a lease guard or a call reads must advance the revision, whoever adds it.
func TestWorkQueueRevisionCoversWhatTheLeaseGuardsRead(t *testing.T) {
	_ = fixtureDB(t)
	db := migrationDB(t)
	ctx := t.Context()
	if missing := uncoveredWorkSources(ctx, t, db); len(missing) != 0 {
		t.Fatalf("the lease guards read tables that advance no revision: %v", missing)
	}
	for _, control := range []struct {
		missing string
		change  string
	}{
		{"portal_workspace_settings", `DROP TRIGGER portal_work_queue_revision_changed ON portal_workspace_settings`},
		{"portal_workspace_settings", `DROP TRIGGER portal_work_queue_revision_changed ON portal_workspace_settings;
 CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed AFTER INSERT OR UPDATE OF display_name OR DELETE ON portal_workspace_settings
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION public.portal_record_work_queue_revision()`},
		{"portal_workspace_settings", `DROP TRIGGER portal_work_queue_revision_changed ON portal_workspace_settings;
 CREATE SCHEMA portal_fixture_other;
 CREATE TABLE portal_fixture_other.portal_workspace_settings(id text);
 CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed AFTER INSERT OR UPDATE OR DELETE ON portal_fixture_other.portal_workspace_settings
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION public.portal_record_work_queue_revision()`},
		{"portal_workspace_settings", `DROP TRIGGER portal_work_queue_revision_changed ON portal_workspace_settings;
 CREATE SCHEMA portal_fixture_other;
 CREATE FUNCTION portal_fixture_other.portal_workspace_settings() RETURNS boolean LANGUAGE sql AS 'SELECT true'`},
		{"portal_hosting_period_heads", `ALTER TABLE portal_hosting_period_heads DISABLE TRIGGER portal_work_queue_revision_changed`},
		{"portal_work_targets", `ALTER TABLE portal_work_targets DISABLE TRIGGER portal_work_queue_revision_changed`},
		{"portal_fixture_source", `CREATE TABLE portal_fixture_source(id text);
 CREATE OR REPLACE FUNCTION public.portal_work_item_open(class text, project text, workspace text, task text) RETURNS boolean
 LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS 'SELECT NOT EXISTS (SELECT 1 FROM public.portal_fixture_source)'`},
	} {
		trial(t, db, func(tx pgx.Tx) {
			fixtureExec(t, tx, control.change)
			if missing := uncoveredWorkSources(ctx, t, tx); !slices.Equal(missing, []string{control.missing}) {
				t.Errorf("the coverage check reports %v, want %s", missing, control.missing)
			}
		})
	}
}

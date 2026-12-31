package identity

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Traverse both the order/change cycle and every indirect reference. An
// added table must be deliberately classified even if it would cascade.
func TestWorkLeaseStorageProjectDeletionCatalogue(t *testing.T) {
	runtime := fixtureDB(t)
	db := migrationDB(t)
	ctx := t.Context()
	trial(t, db, func(tx pgx.Tx) {
		const check = `WITH RECURSIVE linked(id) AS (
   SELECT 'public.portal_requests'::regclass::oid UNION
   SELECT c.conrelid FROM pg_catalog.pg_constraint c JOIN linked l ON c.confrelid=l.id WHERE c.contype='f'
  ), expected AS (SELECT to_regclass('public.'||source)::oid AS id FROM public.portal_project_inventory())
  SELECT coalesce(string_agg(coalesce(c.relname,'missing'),','),'') FROM linked l FULL JOIN expected e USING(id)
  LEFT JOIN pg_catalog.pg_class c ON c.oid=coalesce(l.id,e.id) WHERE l.id IS NULL OR e.id IS NULL`
		verify := func(want string) {
			t.Helper()
			var got string
			if err := tx.QueryRow(ctx, check).Scan(&got); err != nil || got != want {
				t.Fatalf("unclassified request tables %q, want %q: %v", got, want, err)
			}
		}
		verify("")
		fixtureExec(t, tx, `CREATE TABLE public.fictional_deletion_source (fence bigint REFERENCES public.portal_work_leases(fence) ON DELETE CASCADE)`)
		verify("fictional_deletion_source")
	})
	for _, signature := range ownerOnlyFunctions {
		var confined bool
		err := runtime.QueryRow(ctx, `SELECT NOT prosecdef AND proconfig=ARRAY['search_path=pg_catalog, pg_temp']
 AND NOT has_function_privilege(current_user,p.oid,'EXECUTE')
 FROM pg_proc p WHERE oid=$1::text::regprocedure`, signature).Scan(&confined)
		if err != nil || !confined {
			t.Fatal("owner helper path or grant", signature, err)
		}
	}
	var safe bool
	err := runtime.QueryRow(ctx, `SELECT NOT has_table_privilege(current_user,'public.portal_requests','DELETE')
 AND NOT has_function_privilege(current_user,'public.portal_project_snapshot(text)','EXECUTE')
 AND NOT has_function_privilege(current_user,'public.portal_project_inventory()','EXECUTE')
 AND has_function_privilege(current_user,'public.portal_delete_project(text,text,text,uuid,text)','EXECUTE')`).Scan(&safe)
	if err != nil || !safe {
		t.Fatal("web role does not have the narrow deletion grant", err)
	}
}

func deletionActor(t *testing.T, db *pgxpool.Pool) ProjectRemoval {
	t.Helper()
	p := ProjectRemoval{Request: proposalRequestID, Issuer: "https://fiction.invalid", Subject: "archive-operator"}
	if err := db.QueryRow(t.Context(), `INSERT INTO portal_memberships(issuer,subject,client_id,role)
 VALUES ($1,$2,'devantler-tech','operator') RETURNING incarnation::text`, p.Issuer, p.Subject).Scan(&p.Incarnation); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(t.Context(), `SELECT client_id,submitted_at FROM portal_requests WHERE id=$1`, p.Request).Scan(&p.Workspace, &p.CreatedAt); err != nil {
		t.Fatal(err)
	}
	return p
}

// archivedProject is a closed project without an order, and the operator who may delete it.
func archivedProject(t *testing.T) (*browserFixture, *pgxpool.Pool, ProjectRemoval) {
	t.Helper()
	b := acceptanceFixture(t)
	owner := migrationDB(t)
	p := deletionActor(t, owner)
	fixtureExec(t, owner, `INSERT INTO portal_project_archives(request_id,client_id,operator_issuer,operator_subject)
 SELECT id,client_id,'fixture','operator' FROM portal_requests`)
	return b, owner, p
}

// oldAgreement is an accepted offer whose order never led to a payment.
const oldAgreement = `INSERT INTO portal_proposal_acceptances(id,request_id,client_id,client_issuer,client_subject,context_key,proposal_version,visibility_event,content_hash)
 SELECT repeat('A',26),request_id,client_id,'https://fiction.invalid','fixture-customer',repeat('A',26),1,1,repeat('a',64) FROM portal_proposals;
 INSERT INTO portal_orders(id,request_id,client_id,acceptance_id,client_issuer,client_subject,collection,one_time_minor,monthly_minor,monthly_from)
 SELECT repeat('B',26),request_id,client_id,id,client_issuer,client_subject,'invoice',100,0,'2027-01-01' FROM portal_proposal_acceptances;
 INSERT INTO portal_order_charges(order_id,period,identity,gross_minor,net_minor,vat_minor)
 SELECT id,'acceptance','portal-'||id||'-acceptance',100,80,20 FROM portal_orders`

const settleAgreement = `UPDATE portal_order_charges SET state='settled',provider_ref='FICTIONAL',settled_at=clock_timestamp()`

func deletionState(t *testing.T, p ProjectRemoval, db queryRower, want string) string {
	t.Helper()
	var state, token string
	var day *time.Time
	var counts map[string]int
	err := db.QueryRow(t.Context(), `SELECT reason,token,eligible_on,counts FROM public.portal_project_delete_state($1,$2,$3,$4)`,
		p.Request, p.Issuer, p.Subject, p.Incarnation).Scan(&state, &token, &day, &counts)
	if err != nil || state != want || (token != "") != (want == "eligible") || (day != nil) != (want == "records") {
		t.Fatalf("state=%s want %s, date=%v, token present=%v: %v", state, want, day, token != "", err)
	}
	if want == "eligible" && counts["projects"] != 1 {
		t.Fatalf("project total: %v", counts)
	}
	if day != nil && (day.Month() != time.January || day.Day() != 1 || day.Year() < time.Now().Year()+5) {
		t.Fatalf("too early: %s", day)
	}
	return token
}

func TestWorkLeaseStorageProjectDeletionAuthorityAndRestore(t *testing.T) {
	runtime := fixtureDB(t)
	owner := migrationDB(t)
	ctx := t.Context()
	const original = `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief,submitted_at)
 VALUES($1,'fictional-bakery',$1,'app','Fictional order','A fictional brief','2025-03-01 10:00:00Z')`
	fixtureExec(t, owner, original, proposalRequestID)
	fixtureExec(t, owner, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
 VALUES(repeat('X',26),'fictional-bakery',repeat('X',26),'app','Sibling','Keep this project'),
 (repeat('Y',26),'another-workspace',repeat('Y',26),'app','Another client','Keep this too')`)
	p := deletionActor(t, owner)
	deletionState(t, p, runtime, "not-closed")
	fixtureExec(t, owner, `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject)
 SELECT id,client_id,'fixture','operator' FROM portal_requests WHERE id=$1`, p.Request)
	token := deletionState(t, p, runtime, "eligible")
	stale := p
	stale.Incarnation = "00000000-0000-0000-0000-000000000001"
	deletionState(t, stale, runtime, "unavailable")
	for _, trial := range []struct {
		actor ProjectRemoval
		token string
	}{{stale, token}, {p, "stale"}} {
		if err := pgx.BeginFunc(ctx, runtime, func(tx pgx.Tx) error { return trial.actor.delete(ctx, tx, trial.token) }); !errors.Is(err, errOperatorInput) {
			t.Fatal("invalid confirmation accepted", err)
		}
	}
	if err := pgx.BeginFunc(ctx, runtime, func(tx pgx.Tx) error { return p.delete(ctx, tx, token) }); err != nil {
		t.Fatal(err)
	}
	fixtureExec(t, owner, original, p.Request)
	replay := func(entry ProjectRemoval, held bool) error {
		return ReplayProjectRemoval(ctx, runtime, p.Issuer, []string{p.Subject}, entry, func() bool { return held })
	}
	different := p
	different.CreatedAt = different.CreatedAt.Add(time.Second)
	if replay(p, false) == nil || replay(stale, true) == nil || replay(different, true) == nil {
		t.Fatal("restore accepted stale authority, target or hold")
	}
	for range 2 {
		if err := replay(p, true); err != nil {
			t.Fatal("restoring pre-closure copy", err)
		}
	}
	var kept []string
	var logged int
	if err := owner.QueryRow(ctx, `SELECT array_agg(title ORDER BY title),
 (SELECT count(*) FROM portal_operator_audit WHERE action='projects.delete' AND target=$1 AND actor_subject=$2)
 FROM portal_requests`, p.Request, p.Subject).Scan(&kept, &logged); err != nil || !slices.Equal(kept, []string{"Another client", "Sibling"}) || logged != 2 {
		t.Fatalf("retained %v with %d deletion receipts: %v", kept, logged, err)
	}
}

// A synthetic checkout must not turn a separate financial record into a
// test payment. Introduce each protected ledger in isolation.
func mixedCompanyLedger(t *testing.T, db *pgxpool.Pool, actor ProjectRemoval) {
	t.Helper()
	const invoice = `INSERT INTO portal_invoices(request_id,client_id,sequence,expected_sequence,submission_key,acceptance_id,
 proposal_version,visibility_event,content_hash,operator_issuer,operator_subject,reference,purpose,currency,amount_minor,net_minor,vat_minor)
 SELECT request_id,client_id,1,0,repeat('X',26),id,proposal_version,visibility_event,content_hash,
  'fixture','operator','FICTIONAL','invoice','DKK',100,80,20 FROM portal_proposal_acceptances;`
	for name, write := range map[string]string{
		"refund": `INSERT INTO portal_card_money(order_id,reference,kind,amount_minor)
   SELECT id,'cs_test_returned','returned',1 FROM portal_orders`,
		"payment": `INSERT INTO portal_order_charges(order_id,period,identity,gross_minor,net_minor,vat_minor,state,provider_ref,settled_at)
   SELECT id,'acceptance','portal-'||id||'-acceptance',100,80,20,'settled','FICTIONAL',clock_timestamp() FROM portal_orders`,
		"invoice": invoice,
		"credit": invoice + `INSERT INTO portal_credit_transfers(source,reference,request_id,client_id,invoice_sequence,ordinal)
   SELECT 'FICTIONAL','FICTIONAL',request_id,client_id,sequence,1 FROM portal_invoices`,
	} {
		t.Run(name, func(t *testing.T) {
			trial(t, db, func(tx pgx.Tx) {
				fixtureExec(t, tx, write)
				deletionState(t, actor, tx, "records")
			})
		})
	}
}

func TestWorkLeaseStorageProjectDeletionCompanyOrders(t *testing.T) {
	for _, checkout := range []bool{false, true} {
		b := internalOrderFixture(t, operatorWorkspace)
		db := migrationDB(t)
		fixtureExec(t, db, `INSERT INTO portal_internal_funding_workspaces(workspace_id) VALUES('devantler-tech')`)
		_, order := placePaceOrder(t, b, "internal")
		p := deletionActor(t, db)
		fixtureExec(t, db, `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject)
   SELECT id,client_id,'fixture','operator' FROM portal_requests`)
		deletionState(t, p, b.pool, "not-closed")
		fixtureExec(t, db, `INSERT INTO portal_project_archives(request_id,client_id,operator_issuer,operator_subject)
   SELECT id,client_id,'fixture','operator' FROM portal_requests WHERE project_order_id IS NULL`)
		if !checkout {
			deletionState(t, p, b.pool, "hosting")
		}
		fixtureExec(t, db, `INSERT INTO portal_order_ends(order_id,last_month,source)
   SELECT id,date_trunc('month',now())-interval '2 months','stripe' FROM portal_orders;
   INSERT INTO portal_order_completions(order_id,operator_issuer,operator_subject)
   SELECT id,'fixture','operator' FROM portal_orders`)
		if checkout {
			fixtureExec(t, db, `UPDATE portal_orders SET company_test_checkout=true`)
			fixtureExec(t, db, `INSERT INTO portal_company_stripe_checkout_intents(order_id,purpose,attempt,stripe_key,selection,expected_minor)
   VALUES($1,'one-time',1,$2,'{}',299500)`, order, "portal-company-"+secret())
			deletionState(t, p, b.pool, "eligible")
			fixtureExec(t, db, `INSERT INTO portal_company_stripe_checkouts(session_id,order_id,purpose,attempt,expires_at,checkout_url)
   VALUES('cs_test_fixture',$1,'one-time',1,now()+interval '1 hour','https://checkout.stripe.com/c/pay/cs_test_fixture')`, order)
			deletionState(t, p, b.pool, "eligible")
			fixtureExec(t, db, `UPDATE portal_company_stripe_checkouts SET state='paid',paid_at=clock_timestamp()`)
			mixedCompanyLedger(t, db, p)
			fixtureExec(t, db, `INSERT INTO portal_company_stripe_checkout_intents(order_id,purpose,attempt,stripe_key,selection,expected_minor)
 VALUES($1,'monthly',1,$2,'{}',5000)`, order, "portal-company-"+secret())
			fixtureExec(t, db, `INSERT INTO portal_company_stripe_checkouts(session_id,order_id,purpose,attempt,expires_at,state,subscription_id,paid_at)
 VALUES('cs_test_monthly',$1,'monthly',1,now(),'paid','sub_monthly',now())`, order)
			fixtureExec(t, db, `UPDATE portal_company_stripe_checkouts SET cancel_at=now()+interval '1 day' WHERE purpose='monthly'`)
		}
		token := deletionState(t, p, b.pool, "eligible")
		if err := pgx.BeginFunc(t.Context(), b.pool, func(tx pgx.Tx) error { return p.delete(t.Context(), tx, token) }); err != nil {
			t.Fatal(err)
		}
		assertNothingLeft(t, db)
	}
}

func TestWorkLeaseStorageProjectDeletionAccounting(t *testing.T) {
	owner := migrationDB(t)
	b, _ := seedEveryRelation(t)
	p := deletionActor(t, owner)
	deletionState(t, p, b.pool, "records")
	if err := pgx.BeginFunc(t.Context(), b.pool, func(tx pgx.Tx) error { return p.delete(t.Context(), tx, "ignored") }); !errors.Is(err, errOperatorInput) {
		t.Fatal("deleted paid, invoiced or refunded project", err)
	}
	var safe bool
	if err := owner.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM portal_orders) AND EXISTS (SELECT 1 FROM portal_invoices)
 AND EXISTS (SELECT 1 FROM portal_card_money WHERE kind='returned') AND EXISTS (SELECT 1 FROM portal_charge_reversals)
 AND EXISTS (SELECT 1 FROM portal_credit_transfers) AND EXISTS (SELECT 1 FROM portal_order_charges)`).Scan(&safe); err != nil || !safe {
		t.Fatal("missing protected financial history", err)
	}
}

// Hold the same request lock an incoming writer takes. Wait for the
// permanent deletion to reach the database, then let that writer win.
// A repository recorded by mistake must not keep a project for good once it is corrected.
// Work that was done there stays on record, because the other customer's download reads it.
func TestWorkLeaseStorageProjectDeletionAfterRepositoryCorrection(t *testing.T) {
	b, owner, p := archivedProject(t)
	addOtherCustomersProject(t, owner)
	record := func(project, workspace, repository string) {
		t.Helper()
		fixtureExec(t, owner, `INSERT INTO portal_work_targets(request_id,client_id,repository,operator_issuer,operator_subject)
 VALUES($1,$2,'devantler-tech/'||$3,'fixture','operator')`, project, workspace, repository)
	}
	record(p.Request, p.Workspace, "orchard")
	deletionState(t, p, b.pool, "eligible")
	record(otherFixtureRequest, "other-workspace", "orchard")
	deletionState(t, p, b.pool, "shared")
	record(p.Request, p.Workspace, "vineyard")
	deletionState(t, p, b.pool, "eligible")
	record(otherFixtureRequest, "other-workspace", "vineyard")
	deletionState(t, p, b.pool, "shared")
	record(otherFixtureRequest, "other-workspace", "orchard")
	deletionState(t, p, b.pool, "eligible")

	tx := beginFixtureTransaction(t.Context(), t, owner)
	const unguarded = withoutSelection + `, DISABLE TRIGGER portal_admit_active_work_lease`
	fixtureExec(t, tx, unguarded)
	fixtureExec(t, tx, `INSERT INTO portal_work_leases(class,request_id,client_id,repository,order_id,addon_id,charge_period,queue_revision,actor_key,submission_key,acquired_at,expires_at,released_at)
 VALUES('pace',$1,$2,'devantler-tech/orchard','fictional-order','pace-slow',to_char(now(),'YYYY-MM'),0,repeat('a',64),$3,now(),now()+interval '1 hour',now()+interval '1 minute')`,
		p.Request, p.Workspace, secret())
	fixtureExec(t, tx, strings.ReplaceAll(unguarded, "DISABLE", "ENABLE"))
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	deletionState(t, p, b.pool, "shared")
}

func TestWorkLeaseClaimProjectDeletionWaitsForWrites(t *testing.T) {
	b, owner, p := archivedProject(t)
	race := func(name, want string, write func(pgx.Tx)) {
		t.Helper()
		token := deletionState(t, p, b.pool, "eligible")
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		tx := beginFixtureTransaction(ctx, t, owner)
		defer func() { _ = tx.Rollback(ctx) }()
		fixtureExec(t, tx, `SELECT 1 FROM public.portal_requests WHERE id=$1 FOR UPDATE`, p.Request)
		write(tx)
		done := make(chan string, 1)
		go func() {
			var result string
			err := b.pool.QueryRow(ctx, `SELECT public.portal_delete_project($1,$2,$3,$4,$5)`, p.Request, p.Issuer, p.Subject, p.Incarnation, token).Scan(&result)
			if err != nil {
				result = err.Error()
			}
			done <- result
		}()
		waitForFixtureDatabaseLock(ctx, t, owner, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE $1::integer=ANY(pg_blocking_pids(pid)))`, tx.Conn().PgConn().PID())
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if got := <-done; got != want {
			t.Fatalf("%s won, deletion returned %q, want %q", name, got, want)
		}
	}
	race("progress message", "changed", func(tx pgx.Tx) {
		fixtureExec(t, tx, `INSERT INTO portal_project_progress(request_id,client_id,revision,submission_key,stage,operator_issuer,operator_subject)
 SELECT id,client_id,1,$2,'awaiting-input','fixture','operator' FROM portal_requests WHERE id=$1`, p.Request, secret())
	})
	race("worker lease", "agent", func(tx pgx.Tx) {
		// Import a worker already holding the item, as in a restored queue.
		const unguarded = withoutSelection + `, DISABLE TRIGGER portal_admit_active_work_lease`
		fixtureExec(t, tx, unguarded)
		fixtureExec(t, tx, `INSERT INTO portal_work_leases(class,request_id,client_id,order_id,addon_id,charge_period,queue_revision,actor_key,submission_key,acquired_at,expires_at)
 VALUES('pace',$1,$2,'fictional-order','pace-slow',to_char(now(),'YYYY-MM'),0,repeat('a',64),$3,now(),now()+interval '1 hour')`,
			p.Request, p.Workspace, secret())
		fixtureExec(t, tx, strings.ReplaceAll(unguarded, "DISABLE", "ENABLE"))
	})
	fixtureExec(t, owner, `DELETE FROM portal_work_leases`)
	race("new order", "payment", func(tx pgx.Tx) { fixtureExec(t, tx, oldAgreement) })
	deletionState(t, p, b.pool, "payment")
}

// An offer the customer accepted, an order nobody paid and the practice of a preview are no
// bookkeeping records. What remains of them goes with the project. Real money stays.
func TestWorkLeaseStorageProjectDeletionUnpaidOrder(t *testing.T) {
	b, owner, p := archivedProject(t)
	fixtureExec(t, owner, oldAgreement)
	deletionState(t, p, b.pool, "payment")
	fixtureExec(t, owner, `INSERT INTO portal_order_withdrawals(order_id,client_issuer,client_subject)
 SELECT id,client_issuer,client_subject FROM portal_orders`)
	trial(t, owner, func(tx pgx.Tx) {
		fixtureExec(t, tx, settleAgreement)
		deletionState(t, p, tx, "records")
	})
	// An invoice that was credited may have been paid in part first.
	trial(t, owner, func(tx pgx.Tx) {
		fixtureExec(t, tx, `UPDATE portal_order_charges SET state='held',provider_ref='FICTIONAL',void_at=clock_timestamp()`)
		deletionState(t, p, tx, "records")
	})
	token := deletionState(t, p, b.pool, "eligible")
	if err := pgx.BeginFunc(t.Context(), b.pool, func(tx pgx.Tx) error { return p.delete(t.Context(), tx, token) }); err != nil {
		t.Fatal(err)
	}
	assertNothingLeft(t, owner)
}

func assertNothingLeft(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	rows, err := owner.Query(t.Context(), `SELECT source FROM public.portal_project_inventory() ORDER BY source`)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		var kept bool
		if err := owner.QueryRow(t.Context(), "SELECT EXISTS (SELECT 1 FROM "+pgx.Identifier{"public", table}.Sanitize()+")").Scan(&kept); err != nil || kept {
			t.Fatalf("the deletion left records in %s: %v", table, err)
		}
	}
}

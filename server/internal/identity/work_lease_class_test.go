package identity

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const otherFixtureRequest = "BBBBBBBBBBBBBBBBBBBBBBBBBB"

// classLease is one lease as a call would insert it. An empty workspace is the
// fixture's, an empty request the fixture project, and no end means one minute.
type classLease struct {
	class, request, workspace         string
	approval, generation, fix, turn   any
	order, addon, period, ends, stale any
}

func (l classLease) insert(ctx context.Context, db queryRower) (fence int64, err error) {
	if l.request == "" {
		l.request = proposalRequestID
	}
	if l.workspace == "" {
		l.workspace = "private-client-key"
	}
	err = db.QueryRow(ctx, `INSERT INTO portal_work_leases(class,request_id,client_id,approval_id,approval_generation,
 authorization_id,order_id,addon_id,charge_period,turn,queue_revision,actor_key,submission_key,expires_at)
 SELECT NULLIF($1,''),$2,$3,$4,$5,$6,$7,$8,$9,$10,COALESCE($11,revision),repeat('a',64),$12,COALESCE($13,clock_timestamp()+interval '1 minute')
 FROM portal_work_queue_revision RETURNING fence`, l.class, l.request, l.workspace, l.approval, l.generation, l.fix,
		l.order, l.addon, l.period, l.turn, l.stale, secret(), l.ends).Scan(&fence)
	return fence, err
}

// trial runs check on a transaction that is always rolled back.
func trial(t *testing.T, db *pgxpool.Pool, check func(tx pgx.Tx)) {
	t.Helper()
	tx := beginFixtureTransaction(t.Context(), t, db)
	check(tx)
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func refused(t *testing.T, code, what string, err error) {
	t.Helper()
	var databaseError *pgconn.PgError
	if !errors.As(err, &databaseError) || databaseError.Code != code {
		t.Errorf("%s: expected SQL state %s, got %v", what, code, err)
	}
}

func fixtureExec(t *testing.T, db interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, sql string, args ...any) {
	t.Helper()
	if _, err := db.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(sql, err)
	}
}

// withoutSelection reaches the constraints below the two authority triggers.
const withoutSelection = `ALTER TABLE portal_work_leases DISABLE TRIGGER portal_validate_work_lease_selection,
 DISABLE TRIGGER portal_validate_work_lease_window`

// fixFixture has one included fix that an agent may work on now.
func fixFixture(t *testing.T) (*maintenanceFixture, classLease) {
	t.Helper()
	m := newMaintenanceFixture(t)
	task := secret()
	m.authorize(t, "recorded", m.operator, task, m.period, 1, "bug-fix", includedTask)
	return m, classLease{class: "maintenance", fix: task}
}

// projectFixture has one selected, current approval.
func projectFixture(t *testing.T) (*pgxpool.Pool, classLease) {
	t.Helper()
	b, operator := approvalFixture(t)
	approval := savedApproval(t, b, operator)
	return migrationDB(t), classLease{class: "project", approval: approval.ID, generation: 1}
}

func TestWorkLeaseClassesKeepTheirOwnColumns(t *testing.T) {
	m, fix := fixFixture(t)
	pace := classLease{class: "pace", order: "fictional-order", addon: "pace-fast", period: "2027-01"}
	project := classLease{class: "project", approval: secret(), generation: 1}
	fixtureExec(t, m.owner, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
 VALUES($1,'other-workspace',$1,'website','Fictional other website','Lease fixture')`, otherFixtureRequest)
	trial(t, m.owner, func(tx pgx.Tx) {
		fixtureExec(t, tx, withoutSelection)
		attempt := func(what, code string, l classLease) {
			inner, err := tx.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if _, err = l.insert(t.Context(), inner); code != "" {
				refused(t, code, what, err)
			} else if err != nil {
				t.Errorf("%s was refused: %v", what, err)
			}
			if err = inner.Rollback(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		attempt("a complete fix", "", fix)
		attempt("a complete pace feature", "", pace)
		for _, l := range []classLease{project, fix, pace} {
			for column, change := range map[string]func(*classLease){
				"approval":      func(l *classLease) { l.approval = toggled(l.approval, secret()) },
				"generation":    func(l *classLease) { l.generation = toggled(l.generation, 1) },
				"authorization": func(l *classLease) { l.fix = toggled(l.fix, secret()) },
				"order":         func(l *classLease) { l.order = toggled(l.order, "fictional-order") },
				"add-on":        func(l *classLease) { l.addon = toggled(l.addon, "pace-fast") },
				"charge":        func(l *classLease) { l.period = toggled(l.period, "2027-01") },
				"later turn":    func(l *classLease) { l.turn = int64(1) << 40 },
				"turn zero":     func(l *classLease) { l.turn = 0 },
			} {
				wrong := l
				change(&wrong)
				attempt(l.class+" with the wrong "+column, "23514", wrong)
			}
		}
		attempt("an unknown class", "23514", classLease{class: "support"})
		attempt("a lease without a class", "23502", classLease{})
		attempt("another workspace's project", "23503", classLease{class: "pace", request: otherFixtureRequest, order: "o", addon: "a", period: "p"})
		attempt("a fix nobody recorded", "23503", classLease{class: "maintenance", fix: secret()})
		attempt("another project's fix", "23503", classLease{class: "maintenance", request: otherFixtureRequest, workspace: "other-workspace", fix: fix.fix})
		// Only the fence trigger fills an omitted turn.
		fixtureExec(t, tx, `ALTER TABLE portal_work_leases DISABLE TRIGGER portal_assign_work_lease_fence`)
		_, err := tx.Exec(t.Context(), `INSERT INTO portal_work_leases(class,fence,request_id,client_id,authorization_id,queue_revision,actor_key,submission_key,acquired_at,expires_at)
 VALUES('maintenance',1,$1,$2,$3,0,repeat('a',64),$4,now(),now()+interval '1 minute')`, proposalRequestID, m.workspace, fix.fix, secret())
		refused(t, "23502", "a lease without a turn", err)
	})
}

// toggled removes a value a class needs, or gives it one it must not have.
func toggled(value, wrong any) any {
	if value == nil {
		return wrong
	}
	return nil
}

// A pace lease waits for its own authority, whatever its columns say, and each
// of the two authority triggers refuses it without the other.
func TestWorkLeaseRefusesPaceAndUnknownClasses(t *testing.T) {
	db, project := projectFixture(t)
	var order string
	if err := db.QueryRow(t.Context(), `SELECT id FROM portal_orders`).Scan(&order); err != nil {
		t.Fatal(err)
	}
	pace := classLease{class: "pace", order: order, addon: "pace-fast", period: "acceptance"}
	for _, trigger := range []string{"portal_validate_work_lease_selection", "portal_validate_work_lease_window", ""} {
		for _, class := range []string{"pace", "support", ""} {
			for _, l := range []classLease{pace, project} {
				l.class = class
				trial(t, db, func(tx pgx.Tx) {
					if trigger != "" {
						fixtureExec(t, tx, `ALTER TABLE portal_work_leases DISABLE TRIGGER `+trigger)
					}
					_, err := l.insert(t.Context(), tx)
					refused(t, "55000", fmt.Sprintf("class %q without %q", class, trigger), err)
				})
			}
		}
	}
	// The approval's own class is needed too, and each trigger finds that alone.
	for _, class := range []string{"maintenance", "project"} {
		for _, trigger := range []string{"portal_validate_work_lease_selection", "portal_validate_work_lease_window"} {
			l := project
			l.class = class
			if class == "project" {
				l.approval = secret()
			}
			trial(t, db, func(tx pgx.Tx) {
				fixtureExec(t, tx, `ALTER TABLE portal_work_leases DISABLE TRIGGER `+trigger)
				_, err := l.insert(t.Context(), tx)
				refused(t, "55000", "a wrong approval or class without "+trigger, err)
			})
		}
	}
	// The selection refuses an expired approval before the window is considered.
	trial(t, db, func(tx pgx.Tx) {
		fixtureExec(t, tx, `ALTER TABLE portal_work_leases DISABLE TRIGGER portal_validate_work_lease_window`)
		fixtureExec(t, tx, `UPDATE portal_work_approvals SET decided_at=now()-interval '168 hours',expires_at=now()`)
		project.class = "project"
		_, err := project.insert(t.Context(), tx)
		refused(t, "55000", "an expired approval", err)
	})
}

func TestWorkLeaseServesOneExactFix(t *testing.T) {
	m, fix := fixFixture(t)
	ctx := t.Context()
	renewal := secret()
	m.record(t, renewal, m.end, m.end.Add(time.Hour))

	late := fix
	late.ends = m.end.Add(time.Microsecond)
	_, err := late.insert(ctx, m.owner)
	refused(t, "55000", "a window past the period", err)
	late.ends = m.end
	trial(t, m.owner, func(tx pgx.Tx) {
		if _, err := late.insert(ctx, tx); err != nil {
			t.Error("a window that ends with the period was refused", err)
		}
	})
	// A renewal's end never stretches the window of a task bound to this period.
	trial(t, m.owner, func(tx pgx.Tx) {
		fixtureExec(t, tx, `ALTER TABLE portal_work_leases DISABLE TRIGGER portal_validate_work_lease_selection`)
		late.ends = m.end.Add(time.Minute)
		_, err := late.insert(ctx, tx)
		refused(t, "55000", "a window inside the renewal", err)
	})
	for what, l := range map[string]classLease{
		"an unknown fix":          {class: "maintenance", fix: secret()},
		"a missing fix":           {class: "maintenance"},
		"another project's fix":   {class: "maintenance", fix: fix.fix, request: otherFixtureRequest},
		"another workspace's fix": {class: "maintenance", fix: fix.fix, workspace: "other-workspace"},
		"a fix as a project":      {class: "project", fix: fix.fix},
	} {
		_, err := l.insert(ctx, m.owner)
		refused(t, "55000", what, err)
	}
	// Each trigger alone refuses these, even beside a fix that is in order.
	for _, trigger := range []string{"portal_validate_work_lease_selection", "portal_validate_work_lease_window"} {
		for what, l := range map[string]classLease{
			"an unknown fix":    {class: "maintenance", fix: secret()},
			"a project's fix":   {class: "project", fix: fix.fix},
			"a pace fix":        {class: "pace", fix: fix.fix},
			"a support fix":     {class: "support", fix: fix.fix},
			"a fix of no class": {fix: fix.fix},
		} {
			trial(t, m.owner, func(tx pgx.Tx) {
				fixtureExec(t, tx, `ALTER TABLE portal_work_leases DISABLE TRIGGER `+trigger)
				_, err := l.insert(ctx, tx)
				refused(t, "55000", what+" without "+trigger, err)
			})
		}
	}
	// A later end in another revision of the same period lends nothing either.
	trial(t, m.owner, func(tx pgx.Tx) {
		fixtureExec(t, tx, `ALTER TABLE portal_work_leases DISABLE TRIGGER portal_validate_work_lease_selection`)
		fixtureExec(t, tx, `INSERT INTO portal_hosting_period_revisions(request_id,client_id,period_id,revision,acceptance_id,proposal_version,content_hash,starts_at,ends_at,scope,operator_incarnation)
 SELECT request_id,client_id,period_id,2,acceptance_id,proposal_version,content_hash,starts_at,ends_at+interval '1 hour',scope,operator_incarnation
 FROM portal_hosting_period_revisions WHERE period_id=$1`, m.period)
		late.ends = m.end.Add(time.Minute)
		_, err := late.insert(ctx, tx)
		refused(t, "55000", "a window inside a later revision", err)
	})
	// The period is judged when the lease is taken, not when its transaction began.
	trial(t, m.owner, func(tx pgx.Tx) {
		fixtureExec(t, tx, `UPDATE portal_hosting_period_revisions SET starts_at=clock_timestamp() WHERE period_id=$1`, m.period)
		if _, err := fix.insert(ctx, tx); err != nil {
			t.Error("a period that began during the transaction was refused", err)
		}
	})
	// An unreadable answer is a refusal, and another fix's withdrawal is not.
	trial(t, m.owner, func(tx pgx.Tx) {
		fixtureExec(t, tx, `CREATE OR REPLACE FUNCTION public.portal_work_item_open(class text, project text, workspace text, task text) RETURNS boolean
 LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS 'SELECT NULL::boolean'`)
		_, err := fix.insert(ctx, tx)
		refused(t, "55000", "an unknown item state", err)
	})
	withdrawn := secret()
	m.authorize(t, "recorded", m.operator, withdrawn, m.period, 1, "upkeep", includedTask)
	m.revoke(t, "recorded", m.operator, withdrawn)

	fence, err := fix.insert(ctx, m.owner)
	if err != nil {
		t.Fatal("a current fix was refused", err)
	}
	var whole bool
	if err := m.owner.QueryRow(ctx, `SELECT turn=fence AND authorization_id=$2 AND released_at IS NULL FROM portal_work_leases WHERE fence=$1`,
		fence, fix.fix).Scan(&whole); err != nil || !whole {
		t.Fatalf("the first window did not start its own turn: %v", err)
	}
	fixtureExec(t, m.owner, `UPDATE portal_work_leases SET released_at=now() WHERE fence=$1`, fence)
	// A renewal keeps the turn it names.
	again := fix
	again.turn = fence
	next, err := again.insert(ctx, m.owner)
	if err != nil {
		t.Fatal("the next window of the turn was refused", err)
	}
	if err := m.owner.QueryRow(ctx, `SELECT turn=$2 FROM portal_work_leases WHERE fence=$1`, next, fence).Scan(&whole); err != nil || !whole {
		t.Fatalf("the next window lost its turn: %v", err)
	}
	fixtureExec(t, m.owner, `UPDATE portal_work_leases SET released_at=now() WHERE fence=$1`, next)

	// Each of these ends or pauses the fix, and none of them cuts a window short.
	acceptor := m.acceptor(t)
	for what, change := range map[string]string{
		"a closed workspace":   `INSERT INTO portal_workspaces(id) VALUES('private-client-key') ON CONFLICT DO NOTHING; INSERT INTO portal_workspace_settings(workspace_id,closed_at) VALUES('private-client-key',now())`,
		"a corrected period":   `INSERT INTO portal_hosting_period_revisions(request_id,client_id,period_id,revision,acceptance_id,proposal_version,content_hash,starts_at,ends_at,scope,operator_incarnation) SELECT request_id,client_id,period_id,2,acceptance_id,proposal_version,content_hash,starts_at,ends_at,scope,operator_incarnation FROM portal_hosting_period_revisions WHERE period_id='` + m.period + `'; UPDATE portal_hosting_period_heads SET revision=2 WHERE period_id='` + m.period + `'`,
		"a removed customer":   `UPDATE portal_memberships SET revoked=true WHERE incarnation='` + acceptor + `'`,
		"a removed operator":   `UPDATE portal_memberships SET revoked=true WHERE incarnation='` + m.operator + `'`,
		"a period to come":     `UPDATE portal_hosting_period_revisions SET starts_at=now()+interval '30 minutes' WHERE period_id='` + m.period + `'`,
		"a finished fix":       `INSERT INTO portal_work_events(request_id,client_id,authorization_id,submission_key,kind,operator_issuer,operator_subject) SELECT request_id,client_id,authorization_id,repeat('C',26),'finished','i','s' FROM portal_maintenance_authorizations WHERE kind='bug-fix'`,
		"a withdrawn decision": `INSERT INTO portal_maintenance_revocations(request_id,client_id,authorization_id,operator_incarnation) SELECT request_id,client_id,authorization_id,operator_incarnation FROM portal_maintenance_authorizations ON CONFLICT DO NOTHING`,
	} {
		trial(t, m.owner, func(tx pgx.Tx) {
			fixtureExec(t, tx, change)
			_, err := fix.insert(ctx, tx)
			refused(t, "55000", what, err)
		})
	}
	// The project's delivery ends nothing for the fix.
	trial(t, m.owner, func(tx pgx.Tx) {
		fixtureExec(t, tx, `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject) VALUES($1,$2,'i','s')`, proposalRequestID, m.workspace)
		if _, err := fix.insert(ctx, tx); err != nil {
			t.Error("a closed project request ended its fix", err)
		}
	})
}

// The item's own latest state decides, and the project and its fix are two items.
func TestWorkLeaseItemOpenFollowsItsOwnLatestEvent(t *testing.T) {
	m, fix := fixFixture(t)
	ctx := t.Context()
	fixtureExec(t, m.owner, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
 VALUES($1,'other-workspace',$1,'website','Fictional other website','Lease fixture')`, otherFixtureRequest)
	record := func(tx pgx.Tx, kind, request, workspace string, task any) {
		var reason, operator, fence any = nil, "fixture", nil
		if kind == "held" {
			reason = "legal"
		}
		if kind == "ready" || kind == "paused" {
			operator, fence = nil, 1
		}
		note := any(nil)
		if kind == "note" {
			note = "Fictional note"
		}
		fixtureExec(t, tx, `INSERT INTO portal_work_events(request_id,client_id,authorization_id,fence,submission_key,kind,reason,note,operator_issuer,operator_subject)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$9)`, request, workspace, task, fence, secret(), kind, reason, note, operator)
	}
	open := func(tx pgx.Tx, class, request, workspace string, task any) (result bool) {
		if err := tx.QueryRow(ctx, `SELECT public.portal_work_item_open($1,$2,$3,$4)`, class, request, workspace, task).Scan(&result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	for _, item := range []struct {
		class       string
		task, other any
	}{{"project", nil, fix.fix}, {"pace", nil, fix.fix}, {"maintenance", fix.fix, nil}} {
		for _, history := range []struct {
			kinds string
			open  bool
		}{
			{"", true}, {"note", true}, {"paused", true}, {"note,paused", true},
			{"ready", false}, {"held", false}, {"finished", false}, {"resumed", true},
			{"held,note", false}, {"ready,paused", false}, {"finished,note", false},
			{"held,resumed", true}, {"ready,resumed", true}, {"finished,resumed", true},
			{"resumed,held", false}, {"held,resumed,ready", false},
		} {
			trial(t, m.owner, func(tx pgx.Tx) {
				for kind := range strings.SplitSeq(history.kinds, ",") {
					if kind != "" {
						record(tx, kind, proposalRequestID, m.workspace, item.task)
					}
				}
				if got := open(tx, item.class, proposalRequestID, m.workspace, item.task); got != history.open {
					t.Errorf("a %s after %q reads open=%t", item.class, history.kinds, got)
				}
			})
		}
		trial(t, m.owner, func(tx pgx.Tx) {
			record(tx, "held", proposalRequestID, m.workspace, item.other)
			record(tx, "held", otherFixtureRequest, "other-workspace", nil)
			if !open(tx, item.class, proposalRequestID, m.workspace, item.task) {
				t.Errorf("another item's hold closed a %s", item.class)
			}
		})
		for what, change := range map[string]string{
			"closure": `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject) VALUES('` + proposalRequestID + `','private-client-key','i','s')`,
			"completion": `ALTER TABLE portal_orders DISABLE TRIGGER portal_service_order;
 INSERT INTO portal_orders(id,request_id,client_id,acceptance_id,client_issuer,client_subject,collection,one_time_minor,monthly_minor,monthly_from)
 SELECT repeat('E',26),request_id,client_id,id,'i','s','invoice',100,0,'2027-01-01' FROM portal_proposal_acceptances;
 INSERT INTO portal_order_completions(order_id,operator_issuer,operator_subject) VALUES(repeat('E',26),'i','s')`,
			// Only the order's own completion counts, whatever else is complete.
			"foreign completion": `ALTER TABLE portal_order_completions DROP CONSTRAINT portal_order_completions_order_id_fkey;
 ALTER TABLE portal_orders DISABLE TRIGGER portal_service_order;
 INSERT INTO portal_orders(id,request_id,client_id,acceptance_id,client_issuer,client_subject,collection,one_time_minor,monthly_minor,monthly_from)
 SELECT repeat('E',26),request_id,client_id,id,'i','s','invoice',100,0,'2027-01-01' FROM portal_proposal_acceptances;
 INSERT INTO portal_order_completions(order_id,operator_issuer,operator_subject) VALUES(repeat('F',26),'i','s')`,
			"closed workspace": `INSERT INTO portal_workspaces(id) VALUES('private-client-key') ON CONFLICT DO NOTHING; INSERT INTO portal_workspace_settings(workspace_id,closed_at) VALUES('private-client-key',now())`,
			"named workspace":  `INSERT INTO portal_workspaces(id) VALUES('private-client-key') ON CONFLICT DO NOTHING; INSERT INTO portal_workspace_settings(workspace_id,display_name) VALUES('private-client-key','Bakery')`,
		} {
			want := what == "named workspace" || what == "foreign completion" || item.class == "maintenance" && what != "closed workspace"
			trial(t, m.owner, func(tx pgx.Tx) {
				fixtureExec(t, tx, change)
				if got := open(tx, item.class, proposalRequestID, m.workspace, item.task); got != want {
					t.Errorf("a %s with a %s reads open=%t", item.class, what, got)
				}
				if !open(tx, item.class, otherFixtureRequest, "other-workspace", nil) {
					t.Errorf("another workspace's %s closed with a %s", item.class, what)
				}
			})
		}
	}
}

// A committed change refuses a claim that was selected before it, and what the
// change says decides whether a fresh selection may have the next window.
func TestWorkLeaseNextWindowFollowsCommittedChanges(t *testing.T) {
	db, project := projectFixture(t)
	ctx := t.Context()
	fixtureExec(t, db, `INSERT INTO portal_workspaces(id) VALUES('private-client-key') ON CONFLICT DO NOTHING`)
	const event = `INSERT INTO portal_work_events(request_id,client_id,submission_key,kind,reason,operator_issuer,operator_subject)
 VALUES('` + proposalRequestID + `','private-client-key',`
	for _, change := range []struct {
		what, apply, undo string
		open              bool
	}{
		{"a hold", event + `repeat('D',26),'held','operator','i','s')`, `DELETE FROM portal_work_events`, false},
		{"a closed request", `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject) VALUES('` + proposalRequestID + `','private-client-key','i','s')`,
			`DELETE FROM portal_request_closures`, false},
		{"a completed order", `INSERT INTO portal_order_completions(order_id,operator_issuer,operator_subject) SELECT id,'i','s' FROM portal_orders`,
			`DELETE FROM portal_order_completions`, false},
		{"a closed workspace", `INSERT INTO portal_workspace_settings(workspace_id,closed_at) VALUES('private-client-key',now())`,
			`DELETE FROM portal_workspace_settings`, false},
		// The end of monthly billing takes nothing from a paid project.
		{"an ended order", `INSERT INTO portal_order_ends(order_id,last_month,source) SELECT id,'2027-01-01','stripe' FROM portal_orders`,
			`DELETE FROM portal_order_ends`, true},
		{"a new repository", `INSERT INTO portal_work_targets(request_id,client_id,repository,operator_issuer,operator_subject) VALUES('` + proposalRequestID + `','private-client-key','devantler-tech/fictional-bakery','i','s')`,
			`DELETE FROM portal_work_targets`, true},
		{"a withdrawn approval", `INSERT INTO portal_work_revocations(approval_id,request_id,client_id,submission_key,expected_generation,reason,operator_issuer,operator_subject)
 SELECT id,request_id,client_id,repeat('D',26),1,'revoked','i','s' FROM portal_work_approvals`, `DELETE FROM portal_work_revocations`, false},
	} {
		stale := project
		var observed int64
		if err := db.QueryRow(ctx, `SELECT revision FROM portal_work_queue_revision`).Scan(&observed); err != nil {
			t.Fatal(err)
		}
		stale.stale = observed
		fixtureExec(t, db, change.apply)
		_, err := stale.insert(ctx, db)
		refused(t, "55000", change.what+" after the selection", err)
		trial(t, db, func(tx pgx.Tx) {
			_, err := project.insert(ctx, tx)
			if change.open && err != nil {
				t.Errorf("%s ended a paid project: %v", change.what, err)
			} else if !change.open {
				refused(t, "55000", change.what, err)
			}
		})
		fixtureExec(t, db, change.undo)
	}
	if _, err := project.insert(ctx, db); err != nil {
		t.Fatal("the project did not reopen", err)
	}
}

func TestWorkLeaseEventsAndTargetsKeepTheirShape(t *testing.T) {
	m, fix := fixFixture(t)
	ctx := t.Context()
	type event struct{ request, workspace, fix, fence, key, kind, reason, note, reference, issuer, subject any }
	key := secret()
	good := event{request: proposalRequestID, workspace: m.workspace, fence: 7, key: key, kind: "paused"}
	byOperator := event{request: proposalRequestID, workspace: m.workspace, key: secret(), kind: "resumed", issuer: "i", subject: "s"}
	pull := "https://github.com/devantler-tech/fictional-bakery/pull/"
	trial(t, m.owner, func(tx pgx.Tx) {
		attempt := func(what, code string, base event, change func(*event)) {
			change(&base)
			inner, err := tx.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			_, err = inner.Exec(ctx, `INSERT INTO portal_work_events(request_id,client_id,authorization_id,fence,submission_key,kind,reason,note,reference,operator_issuer,operator_subject)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, base.request, base.workspace, base.fix, base.fence, base.key, base.kind, base.reason, base.note, base.reference, base.issuer, base.subject)
			if code != "" {
				refused(t, code, what, err)
			} else if err != nil {
				t.Errorf("%s was refused: %v", what, err)
			}
			if err = inner.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
		}
		fixtureExec(t, tx, `INSERT INTO portal_work_events(request_id,client_id,submission_key,kind,fence) VALUES($1,$2,$3,'paused',1)`, proposalRequestID, m.workspace, key)
		attempt("a used key", "23505", good, func(*event) {})
		good.key = secret()
		for _, kind := range []string{"note", "paused", "ready"} {
			attempt("a worker's "+kind, "", good, func(e *event) { e.kind = kind })
			attempt("an operator's "+kind, "", byOperator, func(e *event) { e.kind = kind })
		}
		for _, kind := range []string{"resumed", "finished"} {
			attempt("an operator's "+kind, "", byOperator, func(e *event) { e.kind = kind })
			attempt("a worker's "+kind, "23514", good, func(e *event) { e.kind = kind })
		}
		for _, reason := range []string{"customer", "operator", "legal", "technology", "hosting-price"} {
			attempt("held for "+reason, "", good, func(e *event) { e.kind, e.reason = "held", reason })
			attempt("paused for "+reason, "23514", good, func(e *event) { e.reason = reason })
		}
		attempt("held for nothing", "23514", good, func(e *event) { e.kind = "held" })
		attempt("held for another reason", "23514", good, func(e *event) { e.kind, e.reason = "held", "lunch" })
		attempt("an unknown kind", "23514", good, func(e *event) { e.kind = "deleted" })
		attempt("no kind", "23502", good, func(e *event) { e.kind = nil })
		attempt("no key", "23502", good, func(e *event) { e.key = nil })
		attempt("a malformed key", "23514", good, func(e *event) { e.key = "short" })
		attempt("fence zero", "23514", good, func(e *event) { e.fence = 0 })
		attempt("nobody", "23514", good, func(e *event) { e.fence = nil })
		attempt("a worker and an operator", "23514", byOperator, func(e *event) { e.kind, e.fence = "note", 7 })
		attempt("a worker with an issuer", "23514", good, func(e *event) { e.issuer = "i" })
		attempt("a worker with a subject", "23514", good, func(e *event) { e.subject = "s" })
		attempt("an operator without a subject", "23514", byOperator, func(e *event) { e.subject = nil })
		attempt("an operator without an issuer", "23514", byOperator, func(e *event) { e.issuer = nil })
		attempt("a full note", "", good, func(e *event) { e.note = strings.Repeat("ø", 1000) })
		attempt("a longer note", "23514", good, func(e *event) { e.note = strings.Repeat("ø", 1001) })
		attempt("a blank note", "23514", good, func(e *event) { e.note = " \n\t" })
		attempt("a pull request", "", good, func(e *event) { e.reference = pull + "12" })
		for _, reference := range []string{"", pull, pull + "0", pull + "12/files", pull + "12\n", pull + "12345678901", "http" + pull[5:] + "12", "x" + pull + "12",
			"https://github.com/another/fictional-bakery/pull/12", "https://githubXcom/devantler-tech/fictional-bakery/pull/12",
			"https://github.com/devantler-tech/Fictional/pull/12", "https://github.com/devantler-tech/.github/pull/12", "https://github.com/devantler-tech/a/../b/pull/12"} {
			attempt(fmt.Sprintf("the reference %q", reference), "23514", good, func(e *event) { e.reference = reference })
		}
		attempt("another workspace's project", "23503", good, func(e *event) { e.workspace = "other-workspace" })
		attempt("no project", "23502", good, func(e *event) { e.request = nil })
		attempt("no workspace", "23502", good, func(e *event) { e.workspace = nil })
		attempt("a recorded fix", "", good, func(e *event) { e.fix = fix.fix })
		attempt("an unrecorded fix", "23503", good, func(e *event) { e.fix = secret() })
	})
	// Numbers and times come from the database, and a number is never used twice.
	for _, table := range []string{"portal_work_events", "portal_work_targets"} {
		columns, values := `request_id,client_id,submission_key,kind,fence`, `$1,$2,$3,'paused',1`
		if table == "portal_work_targets" {
			columns, values = `request_id,client_id,repository,operator_issuer,operator_subject`, `$1,$2,'devantler-tech/'||lower($3),'i','s'`
		}
		for what, attempt := range map[string]struct{ code, sql string }{
			"a chosen number":   {"428C9", `INSERT INTO ` + table + `(seq,` + columns + `) VALUES(1,` + values + `)`},
			"a repeated number": {"23505", `INSERT INTO ` + table + `(seq,` + columns + `) OVERRIDING SYSTEM VALUE VALUES((SELECT max(seq) FROM ` + table + `),` + values + `)`},
			"no time":           {"23502", `INSERT INTO ` + table + `(recorded_at,` + columns + `) VALUES(NULL,` + values + `)`},
		} {
			trial(t, m.owner, func(tx pgx.Tx) {
				fixtureExec(t, tx, `INSERT INTO `+table+`(`+columns+`) VALUES(`+values+`)`, proposalRequestID, m.workspace, secret())
				_, err := tx.Exec(ctx, attempt.sql, proposalRequestID, m.workspace, secret())
				refused(t, attempt.code, what+" in "+table, err)
			})
		}
	}
	fixtureExec(t, m.owner, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
 VALUES($1,'other-workspace',$1,'website','Fictional other website','Lease fixture')`, otherFixtureRequest)
	trial(t, m.owner, func(tx pgx.Tx) {
		for request, workspace := range map[string]string{proposalRequestID: m.workspace, otherFixtureRequest: "other-workspace"} {
			fixtureExec(t, tx, `INSERT INTO portal_work_events(request_id,client_id,submission_key,kind,fence) VALUES($1,$2,$3,'paused',1)`, request, workspace, key)
		}
	})
	target := func(what, code string, args ...any) {
		trial(t, m.owner, func(tx pgx.Tx) {
			_, err := tx.Exec(ctx, `INSERT INTO portal_work_targets(request_id,client_id,repository,operator_issuer,operator_subject) VALUES($1,$2,$3,$4,$5)`, args...)
			if code != "" {
				refused(t, code, what, err)
			} else if err != nil {
				t.Errorf("%s was refused: %v", what, err)
			}
		})
	}
	target("a repository", "", proposalRequestID, m.workspace, "devantler-tech/fictional-bakery", "i", "s")
	target("the longest repository", "", proposalRequestID, m.workspace, "devantler-tech/"+strings.Repeat("a", 100), "i", "s")
	for _, repository := range []string{"", "fictional-bakery", "devantler-tech/", "devantler-tech/Bakery", "another/fictional-bakery", "devantler-tech/.github",
		"devantler-tech/a/b", "devantler-tech/bakery\n", "devantler-tech.bakery", "x-devantler-tech/bakery", "devantler-tech/" + strings.Repeat("a", 101)} {
		target(fmt.Sprintf("the repository %q", repository), "23514", proposalRequestID, m.workspace, repository, "i", "s")
	}
	target("another workspace's project", "23503", proposalRequestID, "other-workspace", "devantler-tech/fictional-bakery", "i", "s")
	for i, what := range []string{"project", "workspace", "repository", "issuer", "subject"} {
		args := []any{proposalRequestID, m.workspace, "devantler-tech/fictional-bakery", "i", "s"}
		args[i] = nil
		target("a target without its "+what, "23502", args...)
	}
}

// seedItemHistory gives the fixture project and its fix a target, events and one
// released lease of each class that a purge must reach by its own key.
func seedItemHistory(t *testing.T, m *maintenanceFixture, fix classLease) (fence int64) {
	t.Helper()
	ctx := t.Context()
	fixtureExec(t, m.owner, `INSERT INTO portal_work_targets(request_id,client_id,repository,operator_issuer,operator_subject) VALUES($1,$2,'devantler-tech/fictional-bakery','i','s')`, proposalRequestID, m.workspace)
	for _, task := range []any{nil, fix.fix} {
		fixtureExec(t, m.owner, `INSERT INTO portal_work_events(request_id,client_id,authorization_id,submission_key,kind,operator_issuer,operator_subject) VALUES($1,$2,$3,$4,'resumed','i','s')`, proposalRequestID, m.workspace, task, secret())
	}
	seedPaceRelease(t, m.owner, proposalRequestID, m.workspace)
	fence, err := fix.insert(ctx, m.owner)
	if err != nil {
		t.Fatal("record the fix lease", err)
	}
	fixtureExec(t, m.owner, `UPDATE portal_work_leases SET released_at=now() WHERE fence=$1`, fence)
	tx := beginFixtureTransaction(ctx, t, m.owner)
	fixtureExec(t, tx, withoutSelection)
	fence, err = classLease{class: "pace", order: "fictional-order", addon: "pace-fast", period: "2027-01"}.insert(ctx, tx)
	if err != nil {
		t.Fatal("record the pace lease below its authority", err)
	}
	fixtureExec(t, tx, `UPDATE portal_work_leases SET released_at=now() WHERE fence=$1`, fence)
	fixtureExec(t, tx, strings.ReplaceAll(withoutSelection, "DISABLE", "ENABLE"))
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return fence
}

func seedPaceRelease(t *testing.T, owner *pgxpool.Pool, request, workspace string) {
	t.Helper()
	fixtureExec(t, owner, `INSERT INTO portal_pace_releases(request_id,client_id,submission_key,request_revision,work_event,hosting_assessment,operator_issuer,operator_subject,operator_incarnation)
 VALUES($1,$2,$3,0,0,'unchanged','i','s',gen_random_uuid())`, request, workspace, secret())
}

func paceReleases(t *testing.T, owner *pgxpool.Pool) (kept int) {
	t.Helper()
	if err := owner.QueryRow(t.Context(), `SELECT count(*) FROM portal_pace_releases`).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	return kept
}

func itemHistory(t *testing.T, db *pgxpool.Pool) (leases, targets, events int, fence int64) {
	t.Helper()
	if err := db.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_work_leases),(SELECT count(*) FROM portal_work_targets),
 (SELECT count(*) FROM portal_work_events),issued_fence FROM portal_work_lease_slot`).Scan(&leases, &targets, &events, &fence); err != nil {
		t.Fatal(err)
	}
	return leases, targets, events, fence
}

func TestWorkLeaseHistoryIsPurgedWithItsCustomer(t *testing.T) {
	m, fix := fixFixture(t)
	fence := seedItemHistory(t, m, fix)
	// Removing only the fix takes its own history and leaves the project's.
	trial(t, m.owner, func(tx pgx.Tx) {
		fixtureExec(t, tx, `DELETE FROM portal_maintenance_authorizations`)
		var fixLeases, fixEvents int
		if err := tx.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_work_leases WHERE authorization_id=$1),
 (SELECT count(*) FROM portal_work_events WHERE authorization_id=$1)`, fix.fix).Scan(&fixLeases, &fixEvents); err != nil || fixLeases != 0 || fixEvents != 0 {
			t.Errorf("removing the fix left %d of its leases and %d of its events: %v", fixLeases, fixEvents, err)
		}
		var leases, targets, events int
		if err := tx.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_work_leases WHERE class='pace'),(SELECT count(*) FROM portal_work_targets),
 (SELECT count(*) FROM portal_work_events WHERE authorization_id IS NULL)`).Scan(&leases, &targets, &events); err != nil || leases != 1 || targets != 1 || events != 1 {
			t.Errorf("removing the fix left %d pace leases, %d targets and %d project events: %v", leases, targets, events, err)
		}
	})
	m.exec(t, `UPDATE portal_memberships SET revoked=true WHERE client_id=$1`, m.workspace)
	if kept := paceReleases(t, m.owner); kept != 1 {
		t.Fatalf("the fixture has %d releases", kept)
	}
	if n := purgeAged(t, m.owner); n != 1 {
		t.Fatalf("the former customer was not purged: %d", n)
	}
	if leases, targets, events, issued := itemHistory(t, m.owner); leases+targets+events+paceReleases(t, m.owner) != 0 || issued != fence {
		t.Fatalf("the purge kept %d leases, %d targets and %d events, and left fence %d of %d", leases, targets, events, issued, fence)
	}
}

func TestWorkLeaseEarlyPurgeTakesTargetsAndEvents(t *testing.T) {
	db := fixtureDB(t)
	owner := migrationDB(t)
	ctx := t.Context()
	fixtureExec(t, owner, `INSERT INTO portal_memberships(issuer,subject,client_id,role) VALUES('https://fixture.invalid','purger','devantler-tech','operator')`)
	fixtureExec(t, owner, `INSERT INTO portal_workspaces(id) VALUES('closed-workspace')`)
	fixtureExec(t, owner, `INSERT INTO portal_workspace_settings(workspace_id,closed_at) VALUES('closed-workspace','2026-11-29 10:00:00Z')`)
	fixtureExec(t, owner, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief) VALUES($1,'closed-workspace',$1,'website','Fictional website','Lease fixture')`, otherFixtureRequest)
	fixtureExec(t, owner, `INSERT INTO portal_work_targets(request_id,client_id,repository,operator_issuer,operator_subject) VALUES($1,'closed-workspace','devantler-tech/fictional-bakery','i','s')`, otherFixtureRequest)
	fixtureExec(t, owner, `INSERT INTO portal_work_events(request_id,client_id,submission_key,kind,operator_issuer,operator_subject) VALUES($1,'closed-workspace',$2,'finished','i','s')`, otherFixtureRequest, secret())
	seedPaceRelease(t, owner, otherFixtureRequest, "closed-workspace")
	var purged bool
	if err := db.QueryRow(ctx, `SELECT public.portal_purge_closed_workspace('closed-workspace','2026-11-29 10:00:00Z','https://fixture.invalid','purger','request')`).Scan(&purged); err != nil || !purged {
		t.Fatalf("the closed workspace was not purged: %v", err)
	}
	if _, targets, events, _ := itemHistory(t, owner); targets+events+paceReleases(t, owner) != 0 {
		t.Fatalf("the early purge kept %d targets and %d events", targets, events)
	}
}

// The upgrade changes nothing about an earlier lease but the new columns.
func TestWorkLeaseClassesPreserveEarlierLeases(t *testing.T) {
	db, fence := activeWorkLeaseForRelease(t)
	ctx := t.Context()
	rewindWorkLeaseClassesFixture(t, db)
	fixtureExec(t, db, `UPDATE portal_work_leases SET released_at=now() WHERE fence=$1`, fence)
	if _, err := insertFixtureEarlierWorkLease(ctx, db, time.Minute); err != nil {
		t.Fatal("record a lease under the earlier schema", err)
	}
	const rows = `SELECT jsonb_agg(to_jsonb(l)-'class'-'turn'-'authorization_id'-'order_id'-'addon_id'-'charge_period'-'repository'-'review_event'-'hosting_period'-'hosting_revision' ORDER BY fence)::text FROM portal_work_leases l`
	var before, after string
	if err := db.QueryRow(ctx, rows).Scan(&before); err != nil || strings.Contains(before, "class") || strings.Count(before, `"fence"`) != 2 {
		t.Fatalf("the rewound lease is not the earlier one: %s, %v", before, err)
	}
	// The migration closes the new tables whatever the store grants by default.
	fixtureExec(t, db, `ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT ON TABLES TO PUBLIC`)
	migrated := Migrate(ctx, db)
	fixtureExec(t, db, `ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE SELECT ON TABLES FROM PUBLIC`)
	if migrated != nil {
		t.Fatal(migrated)
	}
	var open int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM pg_class c,aclexplode(COALESCE(c.relacl,acldefault('r',c.relowner))) acl
 WHERE c.relname IN ('portal_work_targets','portal_work_events') AND acl.grantee=0`).Scan(&open); err != nil || open != 0 {
		t.Fatalf("the upgrade left the new tables open to PUBLIC: %d, %v", open, err)
	}
	// The other tables that the migration made again are open now. Later tests must not inherit that.
	fixtureExec(t, db, `REVOKE SELECT ON ALL TABLES IN SCHEMA public FROM PUBLIC`)
	var historical bool
	if err := db.QueryRow(ctx, rows).Scan(&after); err != nil || before != after {
		t.Fatalf("the upgrade changed an earlier lease: %s, %s, %v", before, after, err)
	}
	if err := db.QueryRow(ctx, `SELECT bool_and(class='project' AND turn=fence AND num_nonnulls(authorization_id,order_id,addon_id,charge_period,review_event,hosting_period,hosting_revision)=0) FROM portal_work_leases`).
		Scan(&historical); err != nil || !historical {
		t.Fatalf("an earlier lease is not a project in its own turn: %v", err)
	}
	var defaults int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_name='portal_work_leases' AND column_default IS NOT NULL`).Scan(&defaults); err != nil || defaults != 0 {
		t.Fatalf("a lease can still omit its class: %d defaults, %v", defaults, err)
	}
}

// fixtureOwnerDB connects as the disposable cluster's owner, who may make roles.
func fixtureOwnerDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(os.Getenv("PORTAL_TEST_MIGRATION_DATABASE_URL"))
	if err != nil || cfg.ConnConfig.Database != "portal_identity_test" {
		t.Fatal("refusing a non-fixture database")
	}
	cfg.ConnConfig.User = "portal_fixture_owner"
	owner, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(owner.Close)
	return owner
}

// Startup refuses every role that could change, remove or pass on the new rows or
// run a lease function, directly, through PUBLIC or through an assumable role.
func TestWorkLeaseStorageStaysOwnerOnly(t *testing.T) {
	runtime := fixtureDB(t)
	ctx := t.Context()
	for _, statement := range []string{
		`SELECT seq FROM portal_work_events`, `SELECT seq FROM portal_work_pauses`,
		`UPDATE portal_work_targets SET repository='devantler-tech/a'`, `DELETE FROM portal_work_targets`,
		`INSERT INTO portal_work_events(request_id,client_id,submission_key,kind,fence) VALUES('r','c',repeat('A',26),'paused',1)`,
		`SELECT class FROM portal_work_leases`, `SELECT public.portal_work_item_open('project','r','c',NULL)`,
	} {
		_, err := runtime.Exec(ctx, statement)
		refused(t, "42501", statement, err)
	}
	owner := fixtureOwnerDB(t)
	check := func(what string, allowed bool, grants ...string) {
		trial(t, owner, func(tx pgx.Tx) {
			fixtureExec(t, tx, `CREATE ROLE portal_fixture_lease NOLOGIN`)
			for _, grant := range append(grants, `SET LOCAL ROLE portal_runtime`) {
				fixtureExec(t, tx, grant)
			}
			if err := checkWorkApprovalRole(ctx, tx); (err == nil) != allowed {
				t.Errorf("startup with %s: %v", what, err)
			}
		})
	}
	check("the ordinary grants", true)
	// Every work function belongs to the queue, its web calls, or order timing.
	var unlisted []string
	calls := append(workQueueCallNames(), orderWorkStartFunction, "public.portal_pace_work_facts(text,timestamptz)")
	ownerOnly := append([]string{completedWorkHoldsFunction}, workLeaseFunctions...)
	if err := owner.QueryRow(ctx, `SELECT COALESCE(array_agg(p.oid::regprocedure::text),'{}') FROM pg_proc p
 WHERE p.pronamespace='public'::regnamespace AND p.proname ~ '_work_' AND p.proname !~ '_work_queue_revision$'
 AND p.oid<>ALL(SELECT name::regprocedure::oid FROM unnest($1::text[]) name)`, append(calls, ownerOnly...)).Scan(&unlisted); err != nil || len(unlisted) != 0 {
		t.Fatalf("the lists miss a function of the queue: %v, %v", unlisted, err)
	}
	for _, function := range ownerOnly {
		var confined bool
		if err := owner.QueryRow(ctx, `SELECT NOT prosecdef AND proconfig=ARRAY['search_path=pg_catalog, pg_temp'] FROM pg_proc WHERE oid=$1::text::regprocedure`, function).Scan(&confined); err != nil || !confined {
			t.Errorf("%s runs outside its own search path or as another role: %v", function, err)
		}
		for _, role := range []string{"portal_runtime", "PUBLIC", "portal_fixture_lease"} {
			check(function+" for "+role, false, `GRANT portal_fixture_lease TO portal_runtime WITH INHERIT FALSE`, `GRANT EXECUTE ON FUNCTION `+function+` TO `+role)
		}
		var public bool
		if err := owner.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_proc p,aclexplode(COALESCE(p.proacl,acldefault('f',p.proowner))) acl
 WHERE p.oid=$1::text::regprocedure AND acl.grantee=0)`, function).Scan(&public); err != nil || public {
			t.Errorf("%s is executable by PUBLIC: %v", function, err)
		}
	}
	for _, table := range []string{"portal_work_targets", "portal_work_events"} {
		for _, role := range []string{"portal_runtime", "portal_fixture_lease"} {
			for _, privilege := range []string{"UPDATE", "UPDATE(recorded_at)", "REFERENCES", "REFERENCES(seq)", "DELETE", "TRUNCATE", "TRIGGER", "MAINTAIN"} {
				check(privilege+" on "+table+" for "+role, false, `GRANT portal_fixture_lease TO portal_runtime WITH INHERIT FALSE`, `GRANT `+privilege+` ON `+table+` TO `+role)
			}
			for _, privilege := range []string{"SELECT", "INSERT", "SELECT(seq)", "INSERT(client_id)"} {
				check("delegable "+privilege+" on "+table+" for "+role, false, `GRANT portal_fixture_lease TO portal_runtime WITH INHERIT FALSE`, `GRANT `+privilege+` ON `+table+` TO `+role+` WITH GRANT OPTION`)
			}
		}
	}
	// An event is added only under the slot, which the web login cannot hold. A later
	// release may grant the rest without stopping this one.
	for _, role := range []string{"portal_runtime", "PUBLIC", "portal_fixture_lease"} {
		for _, privilege := range []string{"INSERT", "INSERT(kind)"} {
			check(privilege+" on events for "+role, false, `GRANT portal_fixture_lease TO portal_runtime WITH INHERIT FALSE`, `GRANT `+privilege+` ON portal_work_events TO `+role)
		}
	}
	check("a later release", true, `GRANT SELECT ON portal_work_events TO portal_runtime`)

	// The migration job takes back whatever it once granted the web login.
	migrator := migrationDB(t)
	trial(t, migrator, func(tx pgx.Tx) {
		fixtureExec(t, tx, `GRANT ALL ON portal_work_targets,portal_work_events,portal_work_leases,portal_work_lease_slot,portal_work_pauses TO portal_runtime`)
		fixtureExec(t, tx, `GRANT EXECUTE ON FUNCTION `+strings.Join(ownerOnly, ",")+` TO portal_runtime`)
		if err := grantRuntime(ctx, tx, "portal_runtime"); err != nil {
			t.Fatal(err)
		}
		var kept bool
		if err := tx.QueryRow(ctx, `SELECT bool_or(has_any_column_privilege('portal_runtime',name,'SELECT,INSERT,UPDATE,REFERENCES') OR has_table_privilege('portal_runtime',name,'DELETE,TRUNCATE,TRIGGER,MAINTAIN'))
 OR (SELECT bool_or(has_function_privilege('portal_runtime',signature,'EXECUTE')) FROM unnest($1::text[]) signature)
 OR has_any_column_privilege('portal_runtime','portal_work_targets','UPDATE,REFERENCES') OR has_table_privilege('portal_runtime','portal_work_targets','DELETE,TRUNCATE,TRIGGER,MAINTAIN')
 FROM unnest(ARRAY['portal_work_events','portal_work_leases','portal_work_lease_slot','portal_pace_releases','portal_work_pauses']) name`, ownerOnly).Scan(&kept); err != nil || kept {
			t.Errorf("the job left the web login a privilege on lease storage: %v", err)
		}
	})
}

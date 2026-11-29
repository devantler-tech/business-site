package identity

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// maintenanceFixture runs the owner-only functions as the migration owner: the
// runtime holds no grant on them until the operator workflow brings its gate.
type maintenanceFixture struct {
	*hostingRevisionFixture
	owner      *pgxpool.Pool
	period     string
	start, end time.Time
}

func newMaintenanceFixture(t *testing.T) *maintenanceFixture {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Microsecond)
	m := &maintenanceFixture{newHostingRevisionFixture(t), migrationDB(t), secret(), now.Add(-time.Hour), now.Add(time.Hour)}
	m.record(t, m.period, m.start, m.end)
	return m
}

func (m *maintenanceFixture) result(ctx context.Context, sql string, args ...any) (result string, err error) {
	err = m.owner.QueryRow(ctx, sql, args...).Scan(&result)
	return result, err
}

const (
	authorizeMaintenance = `SELECT public.portal_authorize_maintenance($1,$2,'proposal-operator',$3::uuid,$4,$5,$6,$7,$8)`
	revokeMaintenance    = `SELECT public.portal_revoke_maintenance($1,$2,'proposal-operator',$3::uuid,$4)`
	includedTask         = "Fix the fictional contact form"
)

func (m *maintenanceFixture) authorize(t *testing.T, want, actor, id, period string, revision int, kind, task string) {
	t.Helper()
	if got, err := m.result(t.Context(), authorizeMaintenance, proposalRequestID, m.f.issuer, actor, id, period, revision, kind, task); err != nil || got != want {
		t.Fatalf("authorize returned %q, want %q: %v", got, want, err)
	}
}

func (m *maintenanceFixture) revoke(t *testing.T, want, actor, id string) {
	t.Helper()
	if got, err := m.result(t.Context(), revokeMaintenance, proposalRequestID, m.f.issuer, actor, id); err != nil || got != want {
		t.Fatalf("revoke returned %q, want %q: %v", got, want, err)
	}
}

func (m *maintenanceFixture) state(t *testing.T, want, actor, id string) {
	t.Helper()
	got, err := m.result(t.Context(), `SELECT coalesce((SELECT state FROM public.portal_operator_maintenance_authorizations($1,$2,$3,'proposal-operator',$4::uuid,101) WHERE authorization_id=$5),'unlisted')`,
		proposalRequestID, m.workspace, m.f.issuer, actor, id)
	if err != nil || got != want {
		t.Fatalf("the task reads %q, want %q: %v", got, want, err)
	}
}

func (m *maintenanceFixture) acceptor(t *testing.T) (incarnation string) {
	t.Helper()
	if err := m.owner.QueryRow(t.Context(), `SELECT client_incarnation::text FROM portal_proposal_acceptances WHERE id=$1`, m.acceptance).Scan(&incarnation); err != nil {
		t.Fatal(err)
	}
	return incarnation
}

// waitForWriter returns once another session waits for the workspace lock.
func (m *maintenanceFixture) waitForWriter(ctx context.Context, t *testing.T) {
	t.Helper()
	waitForFixtureDatabaseLock(ctx, t, m.pool, `SELECT EXISTS(SELECT 1 FROM pg_locks
 WHERE locktype='advisory' AND database=(SELECT oid FROM pg_database WHERE datname=current_database())
   AND classid=$1::oid AND objid=hashtext($2)::oid AND objsubid=2 AND NOT granted)`, workspaceLock, m.workspace)
}

func (m *maintenanceFixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := m.owner.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// restore withdraws and restores one membership; the restored access has a new
// incarnation, which the returned value names.
func (m *maintenanceFixture) restore(t *testing.T, incarnation string) (restored string) {
	t.Helper()
	m.exec(t, `UPDATE portal_memberships SET revoked=true WHERE incarnation=$1::uuid`, incarnation)
	if err := m.owner.QueryRow(t.Context(), `UPDATE portal_memberships SET revoked=false WHERE (issuer,subject,client_id) IN
 (SELECT issuer,subject,client_id FROM portal_membership_transitions WHERE incarnation=$1::uuid) RETURNING incarnation::text`, incarnation).Scan(&restored); err != nil || restored == incarnation {
		t.Fatalf("restore membership: %v", err)
	}
	return restored
}

func TestMaintenanceAuthorizationBindsOneExactRevision(t *testing.T) {
	m := newMaintenanceFixture(t)
	task := secret()
	for name, bad := range map[string][]any{
		"unknown kind":       {task, m.period, 1, "feature", includedTask},
		"missing kind":       {task, m.period, 1, nil, includedTask},
		"blank task":         {task, m.period, 1, "bug-fix", "  "},
		"whitespace task":    {task, m.period, 1, "bug-fix", "\n\t "},
		"malformed identity": {"bad", m.period, 1, "bug-fix", includedTask},
		"missing task":       {task, m.period, 1, "bug-fix", nil},
		"oversized task":     {task, m.period, 1, "bug-fix", strings.Repeat("ø", 1201)},
		"missing identity":   {nil, m.period, 1, "bug-fix", includedTask},
		"missing period":     {task, nil, 1, "bug-fix", includedTask},
		"unknown period":     {task, secret(), 1, "bug-fix", includedTask},
		"unwritten revision": {task, m.period, 2, "bug-fix", includedTask},
		"missing revision":   {task, m.period, nil, "bug-fix", includedTask},
	} {
		if got, err := m.result(t.Context(), authorizeMaintenance, append([]any{proposalRequestID, m.f.issuer, m.operator}, bad...)...); err != nil || got != "conflict" {
			t.Fatalf("%s returned %q: %v", name, got, err)
		}
	}
	m.authorize(t, "denied", "00000000-0000-0000-0000-000000000000", task, m.period, 1, "bug-fix", includedTask)
	acceptor := m.acceptor(t)
	m.authorize(t, "denied", acceptor, task, m.period, 1, "bug-fix", includedTask)
	if got, err := m.result(t.Context(), authorizeMaintenance, secret(), m.f.issuer, m.operator, task, m.period, 1, "bug-fix", includedTask); err != nil || got != "missing" {
		t.Fatalf("an unknown project returned %q: %v", got, err)
	}

	m.authorize(t, "recorded", m.operator, task, m.period, 1, "bug-fix", includedTask)
	m.authorize(t, "recorded", m.operator, task, m.period, 1, "bug-fix", includedTask) // an exact repeat
	m.authorize(t, "conflict", m.operator, task, m.period, 1, "upkeep", includedTask)
	m.authorize(t, "conflict", m.operator, task, m.period, 1, "bug-fix", "Another task")
	m.state(t, "valid", m.operator, task)
	m.state(t, "unlisted", acceptor, task)

	// A renewal is another period: recording it early ends nothing, and its own
	// service has not begun.
	renewal := secret()
	m.record(t, renewal, m.end, m.end.Add(time.Hour))
	m.state(t, "valid", m.operator, task)
	m.authorize(t, "conflict", m.operator, secret(), renewal, 1, "bug-fix", includedTask)

	m.revoke(t, "denied", acceptor, task)
	m.revoke(t, "conflict", m.operator, secret())
	m.revoke(t, "recorded", m.operator, task)
	m.revoke(t, "recorded", m.operator, task)
	m.state(t, "absent", m.operator, task)
	m.authorize(t, "conflict", m.operator, task, m.period, 1, "bug-fix", includedTask)

	// A correction ends the old revision's authority at once, and restoring the
	// earlier values does not bring it back.
	second := secret()
	m.authorize(t, "recorded", m.operator, second, m.period, 1, "upkeep", includedTask)
	m.want(t, "recorded", m.operator, m.period, 1, "disputed", m.start, m.end)
	m.state(t, "absent", m.operator, second)
	m.authorize(t, "conflict", m.operator, secret(), m.period, 2, "bug-fix", includedTask)
	m.want(t, "recorded", m.operator, m.period, 2, "agreed", m.start, m.end)
	m.state(t, "absent", m.operator, second)
	m.authorize(t, "conflict", m.operator, second, m.period, 1, "upkeep", includedTask)
	third := secret()
	m.authorize(t, "recorded", m.operator, third, m.period, 3, "accessibility", includedTask)

	// The end of service is excluded and its start included, to the microsecond.
	for _, edge := range []struct {
		at   time.Time
		want string
	}{{m.start.Add(-time.Microsecond), "paused"}, {m.start, "valid"}, {m.end.Add(-time.Microsecond), "valid"}, {m.end, "absent"}} {
		if got, err := m.result(t.Context(), `SELECT public.portal_maintenance_authority($1,$2,$3,3,$4::uuid,$5)`,
			proposalRequestID, m.workspace, m.period, m.operator, edge.at); err != nil || got != edge.want {
			t.Fatalf("authority at %s is %q, want %q: %v", edge.at, got, edge.want, err)
		}
	}
	if got, err := m.result(t.Context(), `SELECT public.portal_maintenance_authority($1,'another-workspace',$2,3,$3::uuid,clock_timestamp())`,
		proposalRequestID, m.period, m.operator); err != nil || got != "absent" {
		t.Fatalf("authority crossed workspaces: %q, %v", got, err)
	}

	// Inconsistent facts are unavailable, never valid.
	m.exec(t, `UPDATE portal_hosting_period_revisions SET starts_at=$2 WHERE period_id=$1`, renewal, m.end.Add(-time.Microsecond))
	m.state(t, "unavailable", m.operator, third)
	m.authorize(t, "conflict", m.operator, secret(), m.period, 3, "bug-fix", includedTask)
	m.exec(t, `UPDATE portal_hosting_period_revisions SET starts_at=$2 WHERE period_id=$1`, renewal, m.end)

	// A closed workspace pauses authority and refuses a new task, and still
	// lists the task and lets an operator revoke it.
	m.exec(t, `INSERT INTO portal_workspaces(id) VALUES($1) ON CONFLICT DO NOTHING`, m.workspace)
	m.exec(t, `INSERT INTO portal_workspace_settings(workspace_id,closed_at) VALUES($1,clock_timestamp())
 ON CONFLICT (workspace_id) DO UPDATE SET closed_at=EXCLUDED.closed_at`, m.workspace)
	m.state(t, "paused", m.operator, third)
	m.authorize(t, "conflict", m.operator, secret(), m.period, 3, "bug-fix", includedTask)
	// Closing from the portal also deletes the customer memberships: the task
	// then ends for good, and revoking still needs none of them.
	m.exec(t, `DELETE FROM portal_memberships WHERE client_id=$1`, m.workspace)
	m.state(t, "absent", m.operator, third)
	m.revoke(t, "recorded", m.operator, third)
	m.state(t, "absent", m.operator, third)
}

func TestMaintenanceAuthorityEndsWithItsMemberships(t *testing.T) {
	for _, member := range []string{"approver", "acceptor"} {
		t.Run(member, func(t *testing.T) {
			m := newMaintenanceFixture(t)
			task := secret()
			m.authorize(t, "recorded", m.operator, task, m.period, 1, "bug-fix", includedTask)
			acceptor := m.acceptor(t)
			actor := m.operator
			if member == "approver" {
				actor = m.restore(t, m.operator)
				// The bound approver left, so its own repeat is refused and the
				// restored operator cannot claim it. A fresh decision is required.
				m.authorize(t, "denied", m.operator, task, m.period, 1, "bug-fix", includedTask)
				m.authorize(t, "conflict", actor, task, m.period, 1, "bug-fix", includedTask)
				m.authorize(t, "recorded", actor, secret(), m.period, 1, "bug-fix", includedTask)
			} else {
				m.restore(t, acceptor)
				m.authorize(t, "conflict", actor, secret(), m.period, 1, "bug-fix", includedTask)
			}
			m.state(t, "absent", actor, task)
			// Revoking needs neither of them, and answers its own repeat only.
			m.revoke(t, "recorded", actor, task)
			m.revoke(t, "recorded", actor, task)
			m.revoke(t, "conflict", m.restore(t, actor), task)
		})
	}
}

// The bound closes new decisions on one revision. It must not end a recorded
// task, hide it behind newer ended ones or block its revocation.
func TestMaintenanceHistoryBoundOnlyClosesNewDecisions(t *testing.T) {
	m := newMaintenanceFixture(t)
	first := secret()
	m.authorize(t, "recorded", m.operator, first, m.period, 1, "optimization", includedTask)
	const fill = `INSERT INTO portal_maintenance_authorizations(request_id,client_id,authorization_id,period_id,revision,kind,task,operator_incarnation)
 SELECT $1,$2,upper(substr(translate(md5($3||n::text),'0189','AAAA'),1,26)),$3,1,'upkeep','Fictional upkeep',$4::uuid FROM generate_series(1,$5::int) n`
	m.exec(t, fill, proposalRequestID, m.workspace, m.period, m.operator, 98)
	m.exec(t, `INSERT INTO portal_maintenance_revocations(request_id,client_id,authorization_id,operator_incarnation)
 SELECT request_id,client_id,authorization_id,operator_incarnation FROM portal_maintenance_authorizations WHERE authorization_id<>$1`, first)
	last := secret()
	m.authorize(t, "recorded", m.operator, last, m.period, 1, "upkeep", includedTask)
	m.authorize(t, "conflict", m.operator, secret(), m.period, 1, "upkeep", includedTask)
	m.authorize(t, "recorded", m.operator, last, m.period, 1, "upkeep", includedTask)
	m.state(t, "valid", m.operator, first)
	listed, err := m.result(t.Context(), `SELECT string_agg(authorization_id,',') FROM public.portal_operator_maintenance_authorizations($1,$2,$3,'proposal-operator',$4::uuid,2)`,
		proposalRequestID, m.workspace, m.f.issuer, m.operator)
	if err != nil || listed != last+","+first {
		t.Fatalf("revoked history hid a task that still has authority: %q, %v", listed, err)
	}
	m.revoke(t, "recorded", m.operator, first)
	m.state(t, "absent", m.operator, first)
}

// A correction committed while a decision waits must be seen by that decision,
// and a decision never runs on a snapshot taken before its locks.
func TestMaintenanceDecisionsRecheckAfterWaiting(t *testing.T) {
	m := newMaintenanceFixture(t)
	task := secret()
	m.authorize(t, "recorded", m.operator, task, m.period, 1, "bug-fix", includedTask)
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	held := beginFixtureTransaction(ctx, t, m.pool)
	if result, err := m.revise(ctx, held, m.operator, m.period, 1, "cancelled", m.start, m.end); err != nil || result != "recorded" {
		t.Fatalf("correction returned %q: %v", result, err)
	}
	waiting := func(id string) <-chan error {
		answered := make(chan error, 1)
		go func() {
			result, err := m.result(ctx, authorizeMaintenance, proposalRequestID, m.f.issuer, m.operator, id, m.period, 1, "bug-fix", includedTask)
			if err == nil && result != "conflict" {
				err = errors.New("the waiting decision returned " + result)
			}
			answered <- err
		}()
		m.waitForWriter(ctx, t)
		return answered
	}
	late := waiting(secret())
	if err := held.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-late; err != nil {
		t.Fatal(err)
	}
	snapshot := beginFixtureTransaction(ctx, t, m.owner)
	if _, err := snapshot.Exec(ctx, `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ`); err != nil {
		t.Fatal(err)
	}
	var result string
	if err := snapshot.QueryRow(ctx, revokeMaintenance, proposalRequestID, m.f.issuer, m.operator, task).Scan(&result); err != nil || result != "conflict" {
		t.Fatalf("a stale snapshot returned %q: %v", result, err)
	}
}

func TestMaintenanceStorageStaysOwnerOnlyAndPurges(t *testing.T) {
	m := newMaintenanceFixture(t)
	task := secret()
	m.authorize(t, "recorded", m.operator, task, m.period, 1, "bug-fix", includedTask)
	m.revoke(t, "recorded", m.operator, task)
	for _, statement := range []string{
		`SELECT 1 FROM portal_maintenance_authorizations`, `SELECT 1 FROM portal_maintenance_revocations`,
		`SELECT public.portal_authorize_maintenance('','','',NULL,'','',1,'','')`, `SELECT public.portal_revoke_maintenance('','','',NULL,'')`,
		`SELECT public.portal_maintenance_authority('','','',1,NULL,now())`, `SELECT public.portal_lock_maintenance_decision('','','','',NULL,'',1)`,
		`SELECT 1 FROM public.portal_operator_maintenance_authorizations('','','','',NULL,1)`,
	} {
		var refused *pgconn.PgError
		if _, err := m.pool.Exec(t.Context(), statement); !errors.As(err, &refused) || refused.Code != "42501" {
			t.Fatalf("the runtime reached %s: %v", statement, err)
		}
	}
	// The membership guard holds below the functions too.
	acceptor := m.acceptor(t)
	for _, statement := range []string{
		`INSERT INTO portal_maintenance_authorizations SELECT request_id,client_id,'DDDDDDDDDDDDDDDDDDDDDDDDDD',period_id,revision,kind,task,$1::uuid,recorded_at FROM portal_maintenance_authorizations`,
		`INSERT INTO portal_maintenance_revocations SELECT request_id,client_id,authorization_id,$1::uuid,recorded_at FROM portal_maintenance_authorizations`,
	} {
		var refused *pgconn.PgError
		if _, err := m.owner.Exec(t.Context(), statement, acceptor); !errors.As(err, &refused) || refused.Code != "23514" {
			t.Fatalf("a customer membership recorded a decision: %v", err)
		}
	}

	// Another client's purge keeps the history these decisions cite, each on
	// its own; the workspace's own purge removes the decisions.
	m.exec(t, `INSERT INTO portal_memberships(issuer,subject,client_id,role) VALUES($1,'former-approver','devantler-tech','operator'),($1,'former-revoker','devantler-tech','operator')`, m.f.issuer)
	m.exec(t, `WITH decided AS (INSERT INTO portal_maintenance_authorizations
 SELECT d.request_id,d.client_id,'DDDDDDDDDDDDDDDDDDDDDDDDDD',d.period_id,d.revision,d.kind,d.task,a.incarnation,d.recorded_at
 FROM portal_maintenance_authorizations d, portal_memberships a WHERE a.subject='former-approver')
 DELETE FROM portal_maintenance_revocations`)
	m.exec(t, `INSERT INTO portal_maintenance_revocations
 SELECT d.request_id,d.client_id,d.authorization_id,r.incarnation,d.recorded_at
 FROM portal_maintenance_authorizations d, portal_memberships r WHERE r.subject='former-revoker' AND d.authorization_id=$1`, task)
	m.exec(t, `UPDATE portal_memberships SET client_id='retired-operator-client',role='client',revoked=true WHERE subject LIKE 'former-%'`)
	if n := purgeAged(t, m.owner); n != 1 {
		t.Fatalf("the former operators' client was not purged: %d", n)
	}
	var kept int
	if err := m.owner.QueryRow(t.Context(), `SELECT count(DISTINCT subject) FROM portal_membership_transitions WHERE subject LIKE 'former-%'`).Scan(&kept); err != nil || kept != 2 {
		t.Fatalf("the purge kept %d of the two histories that decisions cite: %v", kept, err)
	}
	m.exec(t, `UPDATE portal_memberships SET revoked=true WHERE client_id=$1`, m.workspace)
	purgeAged(t, m.owner)
	if err := m.owner.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_maintenance_authorizations)+(SELECT count(*) FROM portal_maintenance_revocations)`).Scan(&kept); err != nil || kept != 0 {
		t.Fatalf("the workspace purge kept %d maintenance decisions: %v", kept, err)
	}
}

// Neither member may leave between the decision's checks and its commit, even
// when the decision waited for the very revision that names the acceptor.
func TestMaintenanceDecisionHoldsBothMembershipsThroughCommit(t *testing.T) {
	for _, late := range []bool{false, true} {
		m := newMaintenanceFixture(t)
		ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
		held := beginFixtureTransaction(ctx, t, m.owner)
		period, correction := m.period, beginFixtureTransaction(ctx, t, m.pool)
		if late {
			period = secret()
			m.want(t, "recorded", m.operator, m.period, 1, "agreed", m.start, m.start.Add(time.Microsecond))
			if _, err := correction.Exec(ctx, `SELECT public.portal_record_hosting_period($1,$2,'proposal-operator',$3::uuid,$4,$5,$6,$7)`,
				proposalRequestID, m.f.issuer, m.operator, period, m.acceptance, m.start.Add(time.Microsecond), m.end); err != nil {
				t.Fatal(err)
			}
		}
		answered, done := make(chan error, 1), make(chan struct{})
		go func() {
			defer close(done)
			var result string
			err := held.QueryRow(ctx, authorizeMaintenance, proposalRequestID, m.f.issuer, m.operator, secret(), period, 1, "bug-fix", includedTask).Scan(&result)
			if err == nil && result != "recorded" {
				err = errors.New("authorize returned " + result)
			}
			answered <- err
		}()
		// A failure must not roll the transaction back under its running query.
		t.Cleanup(func() {
			cancel()
			<-done
		})
		if late {
			m.waitForWriter(ctx, t)
		}
		if err := correction.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if err := <-answered; err != nil {
			t.Fatal(err)
		}
		for _, member := range []string{m.operator, m.acceptor(t)} {
			leaving := beginFixtureTransaction(ctx, t, m.owner)
			if _, err := leaving.Exec(ctx, `SET LOCAL lock_timeout='50ms'`); err != nil {
				t.Fatal(err)
			}
			var waited *pgconn.PgError
			if _, err := leaving.Exec(ctx, `UPDATE portal_memberships SET revoked=true WHERE incarnation=$1::uuid`, member); !errors.As(err, &waited) || waited.Code != "55P03" {
				t.Fatalf("a membership changed under an uncommitted decision (late revision %t): %v", late, err)
			}
			if err := leaving.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
		}
		if err := held.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

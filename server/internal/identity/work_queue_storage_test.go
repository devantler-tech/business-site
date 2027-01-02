package identity

import (
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// workQueueCallNames lists the calls as the web role is granted them.
func workQueueCallNames() []string {
	return regexp.MustCompile(`public\.portal_\w+\([^)]*\)`).FindAllString(workQueueCalls+","+workReadyReleaseFunction+","+requestReviewCalls+","+workPauseCalls, -1)
}

// A claim takes exactly what its caller read, and nothing of another customer's,
// class's, approval's or moment's.
func TestWorkLeaseClaimRefusesForeignBindings(t *testing.T) {
	q, m, fix := newFixQueueFixture(t)
	ctx := t.Context()
	q.project(t, otherFixtureRequest, "other-workspace", otherSent)
	q.admit(t, otherFixtureRequest)
	worker := q.actor(t)
	type binding struct {
		worker, key, class, request, task, approval, generation any
		revision, fence                                         any
	}
	project := binding{worker: worker, class: "project", request: otherFixtureRequest, generation: int64(1)}
	serve := binding{worker: worker, class: "maintenance", request: proposalRequestID, task: fix}
	var revision, fence int64
	if err := q.owner.QueryRow(ctx, `SELECT revision,issued_fence,(SELECT id FROM portal_work_approvals) FROM portal_work_queue_revision,portal_work_lease_slot`).Scan(&revision, &fence, &project.approval); err != nil {
		t.Fatal(err)
	}
	project.revision, project.fence, serve.revision, serve.fence = revision, fence, revision, fence
	claim := func(tx pgx.Tx, b binding) (word string, err error) {
		if b.key == nil {
			b.key = secret()
		}
		err = tx.QueryRow(ctx, `SELECT public.portal_claim_work($1,$2,$3,$4,$5,$6,$7,$8,$9)`, b.worker, b.key, b.class, b.request, b.task, b.approval, b.generation, b.revision, b.fence).Scan(&word)
		return word, err
	}
	attempt := func(what, want string, b binding, change string) {
		t.Helper()
		trial(t, q.owner, func(tx pgx.Tx) {
			if change != "" {
				fixtureExec(t, tx, change)
			}
			inner, err := tx.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			word, err := claim(inner, b)
			if code := strings.TrimPrefix(want, "SQL "); code != want {
				refused(t, code, what, err)
			} else if err != nil || word != want {
				t.Errorf("%s answered %q, not %q: %v", what, word, want, err)
			}
			if err != nil {
				return
			}
			leases, expected := 0, map[bool]int{true: 1}[want == "recorded"]
			if err := inner.QueryRow(ctx, `SELECT count(*) FROM portal_work_leases`).Scan(&leases); err != nil || leases != expected {
				t.Errorf("%s left %d windows: %v", what, leases, err)
			}
		})
	}
	attempt("a whole project", "recorded", project, "")
	attempt("a whole fix", "recorded", serve, "")
	for _, b := range []binding{project, serve} {
		for what, tc := range map[string]struct {
			want   string
			change func(*binding)
		}{
			"an earlier revision": {"stale", func(b *binding) { b.revision = revision - 1 }},
			"a later revision":    {"stale", func(b *binding) { b.revision = revision + 1 }},
			"no revision":         {"stale", func(b *binding) { b.revision = nil }},
			"an earlier fence":    {"stale", func(b *binding) { b.fence = fence - 1 }},
			"a later fence":       {"stale", func(b *binding) { b.fence = fence + 1 }},
			"no fence":            {"stale", func(b *binding) { b.fence = nil }},
			"an unknown request":  {"stale", func(b *binding) { b.request = secret() }},
			"no request":          {"stale", func(b *binding) { b.request = nil }},
			"the pace class":      {"stale", func(b *binding) { b.class = "pace" }},
			"an unknown class":    {"stale", func(b *binding) { b.class = "support" }},
			"no item":             {"idle", func(b *binding) { b.class = nil }},
			"no worker":           {"conflict", func(b *binding) { b.worker = nil }},
			"a malformed worker":  {"conflict", func(b *binding) { b.worker = "fictional-worker" }},
			"a longer worker":     {"conflict", func(b *binding) { b.worker = worker + "0" }},
			"a malformed key":     {"conflict", func(b *binding) { b.key = "short" }},
			"a longer key":        {"conflict", func(b *binding) { b.key = secret() + "A" }},
			"another approval":    {"stale", func(b *binding) { b.approval, b.class = secret(), "project" }},
			"another decision":    {"stale", func(b *binding) { b.task, b.class = secret(), "maintenance" }},
			"another generation":  {"stale", func(b *binding) { b.generation, b.class = int64(2), "project" }},
			"the other's request": {"stale", func(b *binding) {
				b.request = map[any]any{proposalRequestID: otherFixtureRequest, otherFixtureRequest: proposalRequestID}[b.request]
			}},
			"the other's class":     {"stale", func(b *binding) { b.class = map[any]any{"project": "maintenance", "maintenance": "project"}[b.class] }},
			"both authorities":      {"SQL 23514", func(b *binding) { b.approval, b.generation, b.task = project.approval, project.generation, serve.task }},
			"a fix with a decision": {"SQL 23514", func(b *binding) { b.generation = map[any]any{"project": nil, "maintenance": int64(1)}[b.class] }},
		} {
			changed := b
			tc.change(&changed)
			if what == "a fix with a decision" && b.class == "project" {
				tc.want = "stale"
			}
			if what == "both authorities" && b.class == "project" {
				changed.task = fix
			}
			attempt(b.class.(string)+" with "+what, tc.want, changed, "")
		}
	}
	// What ended between the reading and the claim, with or without a revision.
	attempt("a project that expired", "stale", project, `UPDATE portal_work_approvals SET decided_at=now()-interval '168 hours',expires_at=now()`)
	attempt("a fix whose period ended", "stale", serve, `UPDATE portal_hosting_period_revisions SET ends_at=now()`)
	attempt("a held fix", "stale", serve, `INSERT INTO portal_work_events(request_id,client_id,authorization_id,submission_key,kind,reason,operator_issuer,operator_subject) SELECT request_id,client_id,authorization_id,repeat('D',26),'held','legal','i','s' FROM portal_maintenance_authorizations`)
	attempt("a project without a repository", "stale", project, `DELETE FROM portal_work_targets`)
	attempt("a fix without a repository", "stale", serve, `DELETE FROM portal_work_targets WHERE request_id='`+proposalRequestID+`'`)
	attempt("a claim without a slot", "SQL 55000", serve, `DELETE FROM portal_work_lease_slot`)
	attempt("a claim that serializes", "conflict", serve, `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ`)
	// A window that came and went without an event leaves the same revision behind.
	trial(t, q.owner, func(tx pgx.Tx) {
		if word, err := claim(tx, serve); err != nil || word != "recorded" {
			t.Fatalf("the first claim answered %q: %v", word, err)
		}
		if word, err := claim(tx, project); err != nil || word != "busy" {
			t.Errorf("a claim beside an open window answered %q: %v", word, err)
		}
		idle := project
		idle.class = nil
		if word, err := claim(tx, idle); err != nil || word != "busy" {
			t.Errorf("a call without an item beside an open window answered %q: %v", word, err)
		}
		fixtureExec(t, tx, `ALTER TABLE portal_work_leases DISABLE TRIGGER portal_guard_work_lease_release`)
		fixtureExec(t, tx, `UPDATE portal_work_leases SET acquired_at=acquired_at-interval '31 minutes',expires_at=expires_at-interval '31 minutes'`)
		if word, err := claim(tx, project); err != nil || word != "stale" {
			t.Errorf("a claim that read the queue before another's turn answered %q: %v", word, err)
		}
		project.fence = fence + 1
		if word, err := claim(tx, project); err != nil || word != "recorded" {
			t.Errorf("a claim that read it after that turn answered %q: %v", word, err)
		}
	})
	// The row records what was claimed and nothing the caller could have chosen.
	trial(t, q.owner, func(tx pgx.Tx) {
		serve.key = secret()
		if word, err := claim(tx, serve); err != nil || word != "recorded" {
			t.Fatalf("the claim answered %q: %v", word, err)
		}
		var whole bool
		if err := tx.QueryRow(ctx, `SELECT (fence,turn,class,request_id,client_id,authorization_id,repository,queue_revision,actor_key,submission_key)=($1::bigint,$1::bigint,'maintenance',$2,$3,$4,$5,$6,$7,$8)
 AND num_nonnulls(approval_id,approval_generation,order_id,addon_id,charge_period,released_at)=0 AND expires_at<=$9 AND expires_at-acquired_at BETWEEN interval '29 minutes 59 seconds' AND interval '30 minutes' FROM portal_work_leases`,
			fence+1, proposalRequestID, m.workspace, fix, fixtureRepository, revision, worker, serve.key, m.end).Scan(&whole); err != nil || !whole {
			t.Errorf("the claim recorded another window: %v", err)
		}
		// A window is never taken without the revision its evidence was read at.
		for what, revision := range map[string]any{"an earlier": revision - 1, "a later": revision + 1, "no": nil} {
			var word string
			if err := tx.QueryRow(ctx, `SELECT public.portal_renew_work($1,$2,$3,0,NULL,$4)`, worker, fence+1, secret(), revision).Scan(&word); err != nil || word != "stale" {
				t.Errorf("a renewal under %s revision answered %q: %v", what, word, err)
			}
		}
	})
	// The latest repository of the project counts, and no other project's.
	fixtureExec(t, q.owner, `INSERT INTO portal_work_targets(request_id,client_id,repository,operator_issuer,operator_subject) VALUES($1,$2,'devantler-tech/corrected','i','s'),($3,'other-workspace','devantler-tech/foreign','i','s')`,
		proposalRequestID, m.workspace, otherFixtureRequest)
	if lease := q.claims(t, proposalRequestID, fix); lease.Repository != "devantler-tech/corrected" {
		t.Errorf("the claim names %s", lease.Repository)
	}
	for _, repository := range []string{"", "Bakery", "devantler-tech/", "another/bakery", "devantler-tech/bakery\n", "x-devantler-tech/bakery"} {
		trial(t, q.owner, func(tx pgx.Tx) {
			fixtureExec(t, tx, `ALTER TABLE portal_work_leases DISABLE TRIGGER portal_guard_work_lease_release`)
			_, err := tx.Exec(ctx, `UPDATE portal_work_leases SET repository=$1`, repository)
			refused(t, "23514", "the repository "+repository, err)
		})
	}
}

// Every writing call needs to see what other transactions commit while it waits.
func TestWorkLeaseCallsRefuseAFrozenView(t *testing.T) {
	q, _, fix := newFixQueueFixture(t)
	ctx := t.Context()
	lease := q.claims(t, proposalRequestID, fix)
	worker := q.actor(t)
	for what, call := range map[string]struct {
		sql  string
		args []any
	}{
		"claim":   {`SELECT public.portal_claim_work($1,$2,NULL,NULL,NULL,NULL,NULL,NULL,NULL)`, []any{worker, secret()}},
		"renewal": {`SELECT public.portal_renew_work($1,$2,$3,0,NULL,revision) FROM portal_work_queue_revision`, []any{worker, lease.Fence, secret()}},
		"release": {`SELECT public.portal_release_work($1,$2,$3,0,'paused','n',NULL)`, []any{worker, lease.Fence, secret()}},
		"event":   {operatorEvent, []any{proposalRequestID, fix, q.operator.issuer, q.operator.subject, q.operator.membershipIncarnation, 0, secret(), "note", nil, "n"}},
	} {
		for _, level := range []string{"REPEATABLE READ", "SERIALIZABLE", "READ COMMITTED"} {
			trial(t, q.pool, func(tx pgx.Tx) {
				fixtureExec(t, tx, `SET TRANSACTION ISOLATION LEVEL `+level)
				var word string
				if err := tx.QueryRow(ctx, call.sql, call.args...).Scan(&word); err != nil || (word == "conflict") != (level != "READ COMMITTED") {
					t.Errorf("a %s under %s answered %q: %v", what, level, word, err)
				}
			})
		}
	}
}

// The calls are the web login's only way in. Nobody else may run one, and startup
// refuses a call that is missing, changed, shared or handed on.
func TestWorkLeaseCallsAreLeastPrivilege(t *testing.T) {
	runtime := fixtureDB(t)
	ctx := t.Context()
	owner := fixtureOwnerDB(t)
	if err := checkWorkspaceRole(ctx, runtime); err != nil {
		t.Fatal("the ordinary grants were refused", err)
	}
	calls := append(workQueueCallNames(), projectQueueStatusFunction, orderWorkStartFunction, operatorWaitTimingFunction, agentHistoryCall, agentNoticeCall)
	if len(calls) != 21 {
		t.Fatalf("the calls are %v", calls)
	}
	for _, call := range calls {
		var confined bool
		if err := owner.QueryRow(ctx, `SELECT prosecdef AND proowner=(SELECT relowner FROM pg_class WHERE oid='public.portal_work_leases'::regclass) FROM pg_proc WHERE oid=$1::text::regprocedure`, call).Scan(&confined); err != nil || !confined {
			t.Errorf("%s does not run as the schema owner: %v", call, err)
		}
		for what, change := range map[string]string{
			"nobody's":           `REVOKE EXECUTE ON FUNCTION ` + call + ` FROM portal_runtime`,
			"everybody's":        `GRANT EXECUTE ON FUNCTION ` + call + ` TO PUBLIC`,
			"a delegable":        `GRANT EXECUTE ON FUNCTION ` + call + ` TO portal_runtime WITH GRANT OPTION`,
			"a role's delegable": `CREATE ROLE portal_fixture_caller NOLOGIN; GRANT portal_fixture_caller TO portal_runtime WITH INHERIT FALSE; GRANT EXECUTE ON FUNCTION ` + call + ` TO portal_fixture_caller WITH GRANT OPTION`,
			"an invoker's":       `ALTER FUNCTION ` + call + ` SECURITY INVOKER`,
			"another's":          `ALTER FUNCTION ` + call + ` OWNER TO portal_fixture_owner`,
			"an unconfined":      `ALTER FUNCTION ` + call + ` SET search_path=public,pg_temp`,
			"a missing":          `DROP FUNCTION ` + call,
		} {
			trial(t, owner, func(tx pgx.Tx) {
				fixtureExec(t, tx, change)
				fixtureExec(t, tx, `SET LOCAL ROLE portal_runtime`)
				if err := checkWorkspaceRole(ctx, tx); !errors.Is(err, ErrDenied) {
					t.Errorf("startup with %s %s: %v", what, call, err)
				}
			})
		}
		// A role that was given nothing runs nothing.
		trial(t, owner, func(tx pgx.Tx) {
			fixtureExec(t, tx, `CREATE ROLE portal_fixture_caller NOLOGIN`)
			var may bool
			if err := tx.QueryRow(ctx, `SELECT has_function_privilege('portal_fixture_caller',$1,'EXECUTE')`, call).Scan(&may); err != nil || may {
				t.Errorf("a role without any grant runs %s: %v", call, err)
			}
		})
	}
	// Running the job again leaves the calls and takes back what it once gave beyond them.
	trial(t, migrationDB(t), func(tx pgx.Tx) {
		fixtureExec(t, tx, `GRANT EXECUTE ON FUNCTION `+workQueueCalls+` TO portal_runtime WITH GRANT OPTION`)
		if err := grantRuntime(ctx, tx, "portal_runtime"); err != nil {
			t.Fatal(err)
		}
		for _, call := range calls {
			var exact bool
			if err := tx.QueryRow(ctx, `SELECT has_function_privilege('portal_runtime',$1,'EXECUTE') AND NOT has_function_privilege('portal_runtime',$1,'EXECUTE WITH GRANT OPTION')`, call).Scan(&exact); err != nil || !exact {
				t.Errorf("the job left %s with other privileges: %v", call, err)
			}
		}
	})
}

// Only the calls write a window or an event. Whatever writes an event has the slot by
// then and has refused a caller who has not seen the latest one.
func TestWorkLeaseOnlyTheCallsWriteHistory(t *testing.T) {
	_ = fixtureDB(t)
	db := migrationDB(t)
	ctx := t.Context()
	for write, want := range map[string]string{
		`(INTO|UPDATE|FROM ONLY) +public\.portal_work_events`:         "portal_record_work_event portal_record_work_review portal_release_work_checked portal_renew_work",
		`INSERT INTO +public\.portal_work_leases`:                     "portal_claim_work portal_renew_work",
		`UPDATE +public\.portal_work_leases`:                          "portal_record_pace_review portal_release_work_checked portal_renew_work portal_set_work_pause",
		`DELETE FROM +public\.portal_work_(events|leases|lease_slot)`: "",
		`UPDATE +public\.portal_work_lease_slot`:                      "portal_assign_work_lease_fence",
	} {
		var got string
		if err := db.QueryRow(ctx, `SELECT COALESCE(string_agg(proname,' ' ORDER BY proname),'') FROM pg_proc WHERE pronamespace='public'::regnamespace AND prosrc ~ $1`, write).Scan(&got); err != nil || got != want {
			t.Errorf("%s is written by %q, not %q: %v", write, got, want, err)
		}
	}
	rows, err := db.Query(ctx, `SELECT prosrc FROM pg_proc WHERE prosrc ~ 'INTO public\.portal_work_events'`)
	if err != nil {
		t.Fatal(err)
	}
	sources, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(sources) != 4 {
		t.Fatal(len(sources), err)
	}
	for _, source := range sources {
		slot, seen, write := strings.Index(source, "portal_lock_work_slot("), strings.Index(source, "portal_work_latest_event("), strings.Index(source, "INTO public.portal_work_events")
		if slot < 0 || seen < slot || write < seen {
			t.Errorf("a writer of events skips the slot or the latest event: %s", source)
		}
	}
}

// The upgrade adds the calls beside recorded windows and changes none of them.
func TestWorkLeaseCallsPreserveEarlierLeases(t *testing.T) {
	db, fence := activeWorkLeaseForRelease(t)
	ctx := t.Context()
	rewindWorkQueueCallsFixture(t, db)
	const rows = `SELECT to_jsonb(l)-'repository'-'review_event'-'hosting_period'-'hosting_revision' FROM portal_work_leases l WHERE fence=$1`
	var before, after map[string]any
	if err := db.QueryRow(ctx, rows, fence).Scan(&before); err != nil || len(before) != 17 {
		t.Fatalf("the rewound window is not the earlier one: %v, %v", before, err)
	}
	// The migration closes the calls whatever the store grants by default.
	fixtureExec(t, db, `ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT EXECUTE ON FUNCTIONS TO PUBLIC`)
	migrated := Migrate(ctx, db)
	fixtureExec(t, db, `ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC`)
	if migrated != nil {
		t.Fatal(migrated)
	}
	if err := db.QueryRow(ctx, rows, fence).Scan(&after); err != nil || len(after) != len(before) {
		t.Fatalf("the upgrade changed a recorded window: %v, %v", after, err)
	}
	for column, value := range before {
		if after[column] != value {
			t.Errorf("the upgrade changed %s from %v to %v", column, value, after[column])
		}
	}
	var unnamed bool
	if err := db.QueryRow(ctx, `SELECT num_nonnulls(repository,released_at,review_event,hosting_period,hosting_revision)=0 FROM portal_work_leases WHERE fence=$1`, fence).Scan(&unnamed); err != nil || !unnamed {
		t.Errorf("an earlier window was given a repository: %v", err)
	}
	for _, function := range append(workQueueCallNames(), workLeaseFunctions...) {
		var open bool
		if err := db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_proc p,aclexplode(COALESCE(p.proacl,acldefault('f',p.proowner))) acl
 WHERE p.oid=$1::text::regprocedure AND acl.grantee=0)`, function).Scan(&open); err != nil || open {
			t.Errorf("%s is open to PUBLIC: %v", function, err)
		}
	}
	// Its worker can release an earlier window, and the next claim begins its own turn.
	var worker, word string
	var acquired time.Time
	if err := db.QueryRow(ctx, `SELECT actor_key,acquired_at FROM portal_work_leases WHERE fence=$1`, fence).Scan(&worker, &acquired); err != nil {
		t.Fatal(err)
	}
	key := secret()
	if err := db.QueryRow(ctx, `SELECT public.portal_release_work($1,$2,$3,0,'paused','Fictional result',NULL)`, worker, fence, key).Scan(&word); err != nil || word != "recorded" {
		t.Fatalf("the release of an earlier window answered %q: %v", word, err)
	}
	var recorded bool
	if err := db.QueryRow(ctx, `SELECT (SELECT released_at IS NOT NULL FROM portal_work_leases WHERE fence=$1)
 AND EXISTS(SELECT 1 FROM portal_work_events WHERE fence=$1 AND submission_key=$2 AND kind='paused')`, fence, key).Scan(&recorded); err != nil || !recorded {
		t.Errorf("the release of an earlier window is not recorded: %v", err)
	}
	fixtureExec(t, db, `INSERT INTO portal_work_targets(request_id,client_id,repository,operator_issuer,operator_subject) SELECT id,client_id,$1,'i','s' FROM portal_requests`, fixtureRepository)
	if err := db.QueryRow(ctx, `SELECT public.portal_claim_work($1,$2,'project',l.request_id,NULL,l.approval_id,l.approval_generation,r.revision,s.issued_fence)
 FROM portal_work_leases l,portal_work_queue_revision r,portal_work_lease_slot s WHERE l.fence=$3`, worker, secret(), fence).Scan(&word); err != nil || word != "recorded" {
		t.Fatalf("the claim after an earlier window answered %q: %v", word, err)
	}
	var own bool
	if err := db.QueryRow(ctx, `SELECT turn=fence FROM portal_work_leases WHERE fence>$1`, fence).Scan(&own); err != nil || !own {
		t.Errorf("the claim after an earlier window continues its turn: %v", err)
	}
	var worked int64
	if err := db.QueryRow(ctx, `SELECT COALESCE(sum(worked),0) FROM public.portal_work_time($1)`, monthPeriod(acquired.In(copenhagen))).Scan(&worked); err != nil || worked <= 0 {
		t.Errorf("an earlier window worked %d: %v", worked, err)
	}
}

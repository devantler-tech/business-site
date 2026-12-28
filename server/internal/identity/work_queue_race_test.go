package identity

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	holdRequest = `SELECT pg_advisory_xact_lock(1869820518,hashtext($1))`
	holdSlot    = `SELECT 1 FROM portal_work_lease_slot WHERE singleton FOR UPDATE`
)

func raceContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// Two workers that selected the same item get one claim, and one key gets one window.
func TestWorkLeaseTwoWorkersGetOneClaim(t *testing.T) {
	q := newQueueFixture(t)
	ctx := raceContext(t)
	other := fixtureWorker(q.browserFixture, "another-worker")
	key := secret()
	for _, second := range []struct {
		worker Principal
		key    string
	}{{other, secret()}, {q.worker, key}} {
		// Both have found the slot free and wait to judge the same project.
		holder := beginFixtureTransaction(ctx, t, q.owner)
		fixtureExec(t, holder, holdRequest, proposalRequestID)
		one, two := q.claimLater(ctx, q.worker, key, admitted), q.claimLater(ctx, second.worker, second.key, admitted)
		q.waiting(ctx, t, 2)
		q.slotFree(t, "a selection")
		if err := holder.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		first, next := <-one, <-two
		if second.key == key {
			if first.err != nil || next.err != nil || first.lease.Fence != next.lease.Fence {
				t.Fatalf("one key answered %+v and %+v", first, next)
			}
			break
		}
		if first.err != nil {
			first, next = next, first
		}
		if first.err != nil || first.lease == nil || next.lease != nil || !errors.Is(next.err, workBusy) {
			t.Fatalf("two workers were answered %+v and %+v", first, next)
		}
		var leases int
		if err := q.owner.QueryRow(ctx, `SELECT count(*) FROM portal_work_leases`).Scan(&leases); err != nil || leases != 1 {
			t.Fatalf("two workers took %d windows: %v", leases, err)
		}
		fixtureExec(t, q.owner, `DELETE FROM portal_work_leases`)
	}
}

// A selection beside an open window judges nothing, so it waits for no evidence.
func TestWorkLeaseSelectionBesideAnOpenWindowIsBusy(t *testing.T) {
	q := newQueueFixture(t)
	ctx := raceContext(t)
	other := New(q.pool, q.f.broker, q.flags.NewClient())
	// The second transaction begins after the slot was found free.
	blocked, resume := q.pause(t, "begin", 2)
	waiting := q.claimLater(ctx, q.worker, secret(), admitted)
	reached(t, blocked, waiting)
	if lease, err := other.claimWork(ctx, fixtureWorker(q.browserFixture, "another-worker"), secret(), admitted); err != nil || lease == nil {
		t.Fatalf("the other worker got %+v: %v", lease, err)
	}
	holder := beginFixtureTransaction(ctx, t, q.owner)
	fixtureExec(t, holder, holdRequest, proposalRequestID)
	resume()
	select {
	case got := <-waiting:
		if got.lease != nil || !errors.Is(got.err, workBusy) {
			t.Errorf("a selection beside an open window: %+v, %v", got.lease, got.err)
		}
	case <-time.After(3 * time.Second):
		t.Error("a selection beside an open window waits for evidence")
	}
}

// The slot decides between two calls that read the same queue. The second one gets
// the window only when the first one gives it up.
func TestWorkLeaseSlotDecidesBetweenClaims(t *testing.T) {
	q, _, fix := newFixQueueFixture(t)
	ctx := raceContext(t)
	one, _ := workActor(q.worker)
	two, _ := workActor(fixtureWorker(q.browserFixture, "another-worker"))
	var revision, fence int64
	if err := q.owner.QueryRow(ctx, `SELECT revision,issued_fence FROM portal_work_queue_revision,portal_work_lease_slot`).Scan(&revision, &fence); err != nil {
		t.Fatal(err)
	}
	claim := func(tx pgx.Tx, worker string) (word string, err error) {
		err = tx.QueryRow(ctx, `SELECT public.portal_claim_work($1,$2,'maintenance',$3,$4,NULL,NULL,$5,$6)`, worker, secret(), proposalRequestID, fix, revision, fence).Scan(&word)
		return word, err
	}
	for _, commit := range []bool{false, true} {
		first, second := beginFixtureTransaction(ctx, t, q.pool), beginFixtureTransaction(ctx, t, q.pool)
		if word, err := claim(first, one); err != nil || word != "recorded" {
			t.Fatalf("the first claim answered %q: %v", word, err)
		}
		answer := make(chan string, 1)
		go func() {
			word, err := claim(second, two)
			if err != nil {
				word = err.Error()
			}
			answer <- word
		}()
		q.waiting(ctx, t, 1)
		finish, want := first.Rollback, "recorded"
		if commit {
			finish, want = first.Commit, "busy"
		}
		if err := finish(ctx); err != nil {
			t.Fatal(err)
		}
		if word := <-answer; word != want {
			t.Errorf("the second claim answered %q, not %q", word, want)
		}
		if err := second.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

// A first item that appears before the claim commits is served instead. One that
// appears later waits for the claim, and then for the next selection.
func TestWorkLeaseOlderItemForcesANewSelection(t *testing.T) {
	q := newQueueFixture(t)
	ctx := raceContext(t)
	q.project(t, otherFixtureRequest, "other-workspace", otherSent)
	q.confirm(t, otherFixtureRequest)
	q.target(t, otherFixtureRequest, fixtureRepository)
	input, err := q.svc.prepareWorkApproval(ctx, q.operator, otherFixtureRequest)
	if err != nil {
		t.Fatal(err)
	}
	approved := make(chan error, 1)
	checks := 0
	lease, err := q.svc.claimWork(ctx, q.worker, secret(), func(context.Context, pgx.Tx) error {
		if checks++; checks == 2 {
			go func() {
				_, err := q.svc.persistWorkApproval(ctx, q.operator, otherFixtureRequest, input)
				approved <- err
			}()
			q.waiting(ctx, t, 1)
		}
		return nil
	})
	if err != nil || lease.Request != proposalRequestID {
		t.Fatalf("the claim served %+v: %v", lease, err)
	}
	if err := <-approved; err != nil {
		t.Fatal("the approval did not follow the claim", err)
	}
	q.release(t, lease, "paused")
	q.release(t, q.claims(t, otherFixtureRequest, ""), "paused")

	fixtureExec(t, q.owner, `UPDATE portal_work_current SET approval_id=NULL,generation=generation+1 WHERE request_id=$1`, otherFixtureRequest)
	blocked, resume := q.pause(t, "portal_work_candidates($1)", 1)
	waiting := q.claimLater(ctx, q.worker, secret(), admitted)
	reached(t, blocked, waiting)
	fixtureExec(t, q.owner, `UPDATE portal_work_current SET approval_id=(SELECT id FROM portal_work_approvals WHERE request_id=$1),generation=generation+1 WHERE request_id=$1`, otherFixtureRequest)
	resume()
	if got := <-waiting; got.err != nil || got.lease.Request != otherFixtureRequest {
		t.Fatalf("the selection that was out of date served %+v: %v", got.lease, got.err)
	}
}

// A project that is passed over gives its locks back. When it becomes eligible after
// that and before the claim, the whole selection is made again.
func TestWorkLeaseSkippedProjectGivesItsLocksBack(t *testing.T) {
	q := newQueueFixture(t)
	ctx := raceContext(t)
	q.project(t, otherFixtureRequest, "other-workspace", otherSent)
	q.approve(t, otherFixtureRequest)
	q.target(t, otherFixtureRequest, fixtureRepository)
	checks := 0
	lease, err := q.svc.claimWork(ctx, q.worker, secret(), func(context.Context, pgx.Tx) error {
		if checks++; checks != 2 {
			return nil
		}
		for _, project := range []struct {
			id, workspace string
			free          bool
		}{{otherFixtureRequest, "other-workspace", true}, {proposalRequestID, "private-client-key", false}} {
			trial(t, q.owner, func(tx pgx.Tx) {
				var free bool
				if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(1869820518,hashtext($1))`, project.id).Scan(&free); err != nil || free != project.free {
					t.Errorf("the request lock of %s is free: %t, %v", project.workspace, free, err)
				}
			})
			for what, row := range map[string]string{
				"charge":     `SELECT 1 FROM portal_order_charges c JOIN portal_orders o ON o.id=c.order_id WHERE o.client_id=$1 FOR UPDATE OF c NOWAIT`,
				"membership": `SELECT 1 FROM portal_memberships WHERE client_id=$1 FOR UPDATE NOWAIT`,
			} {
				trial(t, q.owner, func(tx pgx.Tx) {
					if _, err := tx.Exec(ctx, row, project.workspace); (err == nil) != project.free {
						t.Errorf("the %s of %s: %v", what, project.workspace, err)
					}
				})
			}
		}
		return nil
	})
	if err != nil || lease.Request != proposalRequestID {
		t.Fatalf("the claim served %+v: %v", lease, err)
	}
	q.release(t, lease, "paused")

	blocked, resume := q.pause(t, "pg_advisory_xact_lock(1869820518", 2)
	waiting := q.claimLater(ctx, q.worker, secret(), admitted)
	reached(t, blocked, waiting)
	q.confirm(t, otherFixtureRequest)
	resume()
	if got := <-waiting; got.err != nil || got.lease.Request != otherFixtureRequest {
		t.Fatalf("a selection that passed over an eligible project served %+v: %v", got.lease, got.err)
	}
}

// A call starts again at most twice, and then says that the facts keep moving.
func TestWorkLeaseStopsSelectingAfterThreeAttempts(t *testing.T) {
	q := newQueueFixture(t)
	ctx := t.Context()
	held := q.claims(t, proposalRequestID, "")
	var lock string
	if err := q.owner.QueryRow(ctx, `SELECT pg_get_functiondef('public.portal_lock_work_queue_revision(bigint)'::regprocedure)`).Scan(&lock); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := q.owner.Exec(context.Background(), lock+`; DROP SEQUENCE portal_fixture_attempts`); err != nil {
			t.Error("restore the revision lock", err)
		}
	})
	fixtureExec(t, q.owner, `CREATE SEQUENCE portal_fixture_attempts`)
	moving := func(until int) {
		t.Helper()
		fixtureExec(t, q.owner, `ALTER SEQUENCE portal_fixture_attempts RESTART; CREATE OR REPLACE FUNCTION public.portal_lock_work_queue_revision(expected bigint) RETURNS boolean
 LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS 'BEGIN RETURN nextval(''public.portal_fixture_attempts'')>`+map[int]string{2: "2", 3: "3"}[until]+`; END'`)
	}
	attempts := func(want int64) {
		t.Helper()
		var made int64
		if err := q.owner.QueryRow(ctx, `SELECT last_value FROM portal_fixture_attempts`).Scan(&made); err != nil || made != want {
			t.Errorf("%d attempts were made, not %d: %v", made, want, err)
		}
	}
	moving(3)
	q.refuses(t, "facts that keep moving", workChanged, held)
	attempts(3)
	moving(2)
	held = q.renew(t, held)
	q.release(t, held, "paused")
	moving(3)
	if lease, err := q.svc.claimWork(ctx, q.worker, secret(), admitted); lease != nil || !errors.Is(err, workChanged) {
		t.Errorf("a claim while the facts keep moving: %+v, %v", lease, err)
	}
	attempts(3)
	moving(2)
	q.claims(t, proposalRequestID, "")
}

// Every call waits for evidence before it has the slot, so nothing that holds evidence
// and waits for the revision can wait for it. Each lock is shown one at a time.
func TestWorkLeaseCallsLockEvidenceBeforeTheSlot(t *testing.T) {
	q, _, fix := newFixQueueFixture(t)
	ctx := raceContext(t)
	q.project(t, otherFixtureRequest, "other-workspace", otherSent)
	q.admit(t, otherFixtureRequest)
	var seen int64
	event := func(request string, task any) func() error {
		return func() error {
			var word string
			err := q.pool.QueryRow(ctx, operatorEvent, request, task, q.operator.issuer, q.operator.subject, q.operator.membershipIncarnation, seen, secret(), "note", nil, "n").Scan(&word)
			if err == nil && word != "recorded" {
				err = errors.New(word)
			}
			return err
		}
	}
	var held *workLease
	claim := func() (err error) {
		held, err = q.svc.claimWork(ctx, q.worker, secret(), admitted)
		if err == nil && held == nil {
			err = errors.New("nothing was served")
		}
		return err
	}
	renew := func() (err error) {
		held, err = q.svc.renewWork(ctx, q.worker, workRenewal{Fence: held.Fence, Event: held.Event, Key: secret()}, admitted)
		return err
	}
	release := func() error {
		return q.svc.releaseWork(ctx, q.worker, workRelease{Fence: held.Fence, Event: held.Event, Key: secret(), Outcome: "paused", Note: "n"}, admitted)
	}
	behind := func(what, lock string, args []any, call func() error) {
		t.Helper()
		seen = q.latest(t, proposalRequestID, fix)
		holder := beginFixtureTransaction(ctx, t, q.owner)
		fixtureExec(t, holder, lock, args...)
		done := make(chan error, 1)
		go func() { done <- call() }()
		q.waiting(ctx, t, 1)
		q.slotFree(t, what)
		if err := holder.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Errorf("%s after its wait: %v", what, err)
		}
	}
	const request = `SELECT 1 FROM portal_requests WHERE id=$1 FOR UPDATE`
	const decision = `SELECT 1 FROM portal_maintenance_authorizations WHERE authorization_id=$1 FOR UPDATE`
	const approval = `SELECT 1 FROM portal_work_approvals WHERE request_id=$1 FOR UPDATE`
	for _, row := range []struct {
		name, lock string
		arg        any
	}{{"request", request, proposalRequestID}, {"decision", decision, fix}} {
		behind("a fix's claim behind its "+row.name, row.lock, []any{row.arg}, claim)
		behind("a fix's renewal behind its "+row.name, row.lock, []any{row.arg}, renew)
		behind("a fix's release behind its "+row.name, row.lock, []any{row.arg}, release)
		behind("an event behind the fix's "+row.name, row.lock, []any{row.arg}, event(proposalRequestID, fix))
	}
	behind("an event behind the operator's membership", `SELECT 1 FROM portal_memberships WHERE incarnation=$1::uuid FOR UPDATE`,
		[]any{q.operator.membershipIncarnation}, event(proposalRequestID, fix))
	setEligibilityFlags(t, q.browserFixture, without(queueFlags(), "portal-included-tasks"))
	for _, row := range []struct {
		name, lock string
		arg        any
	}{{"request", request, otherFixtureRequest}, {"approval", approval, otherFixtureRequest}, {"request lock", holdRequest, otherFixtureRequest},
		{"customer", `SELECT 1 FROM portal_memberships WHERE client_id=$1 FOR UPDATE`, "other-workspace"},
		{"charge", `SELECT 1 FROM portal_order_charges c JOIN portal_orders o ON o.id=c.order_id WHERE o.request_id=$1 FOR UPDATE OF c`, otherFixtureRequest}} {
		behind("a project's claim behind its "+row.name, row.lock, []any{row.arg}, claim)
		behind("a project's renewal behind its "+row.name, row.lock, []any{row.arg}, renew)
		if row.name == "request" || row.name == "approval" {
			behind("a project's release behind its "+row.name, row.lock, []any{row.arg}, release)
		} else if err := release(); err != nil {
			t.Fatal(err)
		}
	}
}

// The slot comes before the lease and the revision, in every call that writes.
func TestWorkLeaseCallsTakeTheSlotBeforeTheLeaseAndTheRevision(t *testing.T) {
	q := newQueueFixture(t)
	ctx := raceContext(t)
	var held *workLease
	for _, call := range []struct {
		name string
		run  func() error
	}{
		{"claim", func() (err error) { held, err = q.svc.claimWork(ctx, q.worker, secret(), admitted); return err }},
		{"renewal", func() (err error) {
			held, err = q.svc.renewWork(ctx, q.worker, workRenewal{Fence: held.Fence, Event: held.Event, Key: secret()}, admitted)
			return err
		}},
		{"release", func() error {
			return q.svc.releaseWork(ctx, q.worker, workRelease{Fence: held.Fence, Event: held.Event, Key: secret(), Outcome: "ready", Note: "n"}, admitted)
		}},
		{"event", func() error {
			var word string
			err := q.pool.QueryRow(ctx, operatorEvent, proposalRequestID, nil, q.operator.issuer, q.operator.subject, q.operator.membershipIncarnation, q.latest(t, proposalRequestID, nil), secret(), "resumed", nil, nil).Scan(&word)
			if err == nil && word != "recorded" {
				err = errors.New("the event answered " + word)
			}
			return err
		}},
		{"next claim", func() (err error) { held, err = q.svc.claimWork(ctx, q.worker, secret(), admitted); return err }},
	} {
		holder := beginFixtureTransaction(ctx, t, q.owner)
		fixtureExec(t, holder, holdSlot)
		done := make(chan error, 1)
		go func() { done <- call.run() }()
		q.waiting(ctx, t, 1)
		for _, row := range []string{`SELECT 1 FROM portal_work_leases FOR UPDATE NOWAIT`, `SELECT 1 FROM portal_work_queue_revision FOR UPDATE NOWAIT`} {
			trial(t, q.owner, func(tx pgx.Tx) {
				if _, err := tx.Exec(ctx, row); err != nil {
					t.Errorf("the %s waits for the slot and already holds what %s locks: %v", call.name, row, err)
				}
			})
		}
		if err := holder.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatalf("the %s after its wait: %v", call.name, err)
		}
	}
}

// Each call is judged when it has the slot, not when it began to wait for it.
func TestWorkLeaseCallsAreJudgedAfterTheirWait(t *testing.T) {
	q := newQueueFixture(t)
	ctx := raceContext(t)
	worker := q.actor(t)
	for _, call := range []struct {
		name, sql, want, change string
	}{
		{"claim", `SELECT public.portal_claim_work($1,$4,NULL,NULL,NULL,NULL,NULL,NULL,$2) WHERE $3::text IS NOT NULL`, "lost", `UPDATE portal_work_leases SET released_at=clock_timestamp() WHERE fence=$1`},
		{"renewal", `SELECT public.portal_renew_work($1,$2,$3,0,NULL,revision) FROM portal_work_queue_revision WHERE $4::text IS NOT NULL`, "lost", `UPDATE portal_work_leases SET expires_at=clock_timestamp() WHERE fence=$1`},
		{"release", `SELECT public.portal_release_work($1,$2,$3,0,'paused','n',NULL) WHERE $4::text IS NOT NULL`, "lost", `UPDATE portal_work_leases SET expires_at=clock_timestamp() WHERE fence=$1`},
		{"ready release", `SELECT public.portal_release_work_checked($1,$2,$3,0,'ready','n',NULL,revision) FROM portal_work_queue_revision WHERE $4::text IS NOT NULL`, "lost", `UPDATE portal_work_leases SET expires_at=clock_timestamp() WHERE fence=$1`},
	} {
		key := secret()
		lease, err := q.svc.claimWork(ctx, q.worker, key, admitted)
		if err != nil || lease == nil {
			t.Fatalf("the claim before the %s: %+v, %v", call.name, lease, err)
		}
		holder := beginFixtureTransaction(ctx, t, q.owner)
		fixtureExec(t, holder, holdSlot)
		answer := make(chan string, 1)
		go func() {
			var word string
			if err := q.pool.QueryRow(ctx, call.sql, worker, lease.Fence, secret(), key).Scan(&word); err != nil {
				word = err.Error()
			}
			answer <- word
		}()
		q.waiting(ctx, t, 1)
		fixtureExec(t, holder, `ALTER TABLE portal_work_leases DISABLE TRIGGER portal_guard_work_lease_release`)
		fixtureExec(t, holder, call.change, lease.Fence)
		fixtureExec(t, holder, `ALTER TABLE portal_work_leases ENABLE TRIGGER portal_guard_work_lease_release`)
		if err := holder.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if word := <-answer; word != call.want {
			t.Errorf("a %s of a window that ended during its wait answered %q", call.name, word)
		}
	}
}

// A renewal has its lease before it holds the revision.
func TestWorkLeaseRenewalLocksItsLeaseBeforeTheRevision(t *testing.T) {
	q := newQueueFixture(t)
	ctx := raceContext(t)
	held := q.claims(t, proposalRequestID, "")
	holder := beginFixtureTransaction(ctx, t, q.owner)
	fixtureExec(t, holder, `SELECT 1 FROM portal_work_leases WHERE fence=$1 FOR UPDATE`, held.Fence)
	renewed := make(chan error, 1)
	go func() {
		_, err := q.svc.renewWork(ctx, q.worker, workRenewal{Fence: held.Fence, Event: held.Event, Key: secret()}, admitted)
		renewed <- err
	}()
	q.waiting(ctx, t, 1)
	trial(t, q.owner, func(tx pgx.Tx) {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM portal_work_queue_revision FOR UPDATE NOWAIT`); err != nil {
			t.Errorf("the renewal holds the revision while it waits for its lease: %v", err)
		}
	})
	if err := holder.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-renewed; err != nil {
		t.Fatal("the renewal after its wait", err)
	}
}

// A purge that has deleted the evidence waits for the revision. A call that comes
// meanwhile waits without the slot and then finds its window gone.
func TestWorkLeaseCallsFollowARemovedProject(t *testing.T) {
	q := newQueueFixture(t)
	ctx := raceContext(t)
	for _, name := range []string{"renewal", "release"} {
		held := q.claims(t, proposalRequestID, "")
		purge := beginFixtureTransaction(ctx, t, q.owner)
		fixtureExec(t, purge, `DELETE FROM portal_work_current`)
		fixtureExec(t, purge, `DELETE FROM portal_work_approvals`)
		done := make(chan error, 1)
		go func() {
			if name == "release" {
				done <- q.svc.releaseWork(ctx, q.worker, workRelease{Fence: held.Fence, Event: held.Event, Key: secret(), Outcome: "paused", Note: "n"}, admitted)
				return
			}
			worker, _ := workActor(q.worker)
			var word string
			err := q.pool.QueryRow(ctx, `SELECT public.portal_renew_work($1,$2,$3,0,NULL,revision) FROM portal_work_queue_revision`, worker, held.Fence, secret()).Scan(&word)
			if err == nil {
				err = workOutcome(word)
			}
			done <- err
		}()
		q.waiting(ctx, t, 1)
		q.slotFree(t, "the "+name)
		if err := purge.Commit(ctx); err != nil {
			t.Fatal("the purge did not commit", err)
		}
		if err := <-done; !errors.Is(err, workLost) {
			t.Errorf("a %s of a removed project: %v", name, err)
		}
		q.approve(t, proposalRequestID)
	}
}

// A hold and a claim take turns. Whichever has the slot first is seen by the other.
func TestWorkLeaseHoldAndClaimTakeTurns(t *testing.T) {
	q := newQueueFixture(t)
	ctx := raceContext(t)
	hold := func(db queryRower, seen int64) (word string, err error) {
		err = db.QueryRow(ctx, operatorEvent, proposalRequestID, nil, q.operator.issuer, q.operator.subject, q.operator.membershipIncarnation, seen, secret(), "held", "legal", nil).Scan(&word)
		return word, err
	}
	later := func(seen int64) <-chan string {
		answer := make(chan string, 1)
		go func() {
			word, err := hold(q.pool, seen)
			if err != nil {
				word = err.Error()
			}
			answer <- word
		}()
		q.waiting(ctx, t, 1)
		return answer
	}
	// The claim first: the hold follows it, and stops the next renewal.
	var held <-chan string
	checks := 0
	lease, err := q.svc.claimWork(ctx, q.worker, secret(), func(context.Context, pgx.Tx) error {
		if checks++; checks == 2 {
			held = later(0)
		}
		return nil
	})
	if err != nil || lease == nil {
		t.Fatalf("the claim served %+v: %v", lease, err)
	}
	if word := <-held; word != "recorded" {
		t.Fatalf("the hold answered %q", word)
	}
	lease.Event = q.latest(t, proposalRequestID, nil)
	q.refuses(t, "the hold", workStopped, lease)
	q.release(t, lease, "paused")
	q.decide(t, "recorded", proposalRequestID, nil, "resumed", nil, nil)

	// The hold first: the claim that selected the item before it serves nothing.
	holder := beginFixtureTransaction(ctx, t, q.pool)
	blocked, resume := q.pause(t, "portal_work_candidates($1)", 1)
	waiting := q.claimLater(ctx, q.worker, secret(), admitted)
	reached(t, blocked, waiting)
	if word, err := hold(holder, q.latest(t, proposalRequestID, nil)); err != nil || word != "recorded" {
		t.Fatalf("the hold answered %q: %v", word, err)
	}
	resume()
	q.waiting(ctx, t, 1)
	if err := holder.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if got := <-waiting; got.err != nil || got.lease != nil {
		t.Fatalf("a held item was served: %+v, %v", got.lease, got.err)
	}

	// Two operators who saw the same event: the second is told to look again. So is a
	// worker whose item the operator has just held, and an operator behind a release.
	q.decide(t, "recorded", proposalRequestID, nil, "resumed", nil, nil)
	seen := q.latest(t, proposalRequestID, nil)
	first := beginFixtureTransaction(ctx, t, q.pool)
	if word, err := hold(first, seen); err != nil || word != "recorded" {
		t.Fatalf("the first hold answered %q: %v", word, err)
	}
	second := later(seen)
	if err := first.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if word := <-second; word != "conflict" {
		t.Errorf("a hold behind an unseen hold answered %q", word)
	}
	q.decide(t, "recorded", proposalRequestID, nil, "resumed", nil, nil)
	lease = q.claims(t, proposalRequestID, "")
	first = beginFixtureTransaction(ctx, t, q.pool)
	if word, err := hold(first, lease.Event); err != nil || word != "recorded" {
		t.Fatalf("the hold answered %q: %v", word, err)
	}
	release := workRelease{Fence: lease.Fence, Event: lease.Event, Key: secret(), Outcome: "ready", Note: "n"}
	done := make(chan error, 1)
	go func() { done <- q.svc.releaseWork(ctx, q.worker, release, admitted) }()
	q.waiting(ctx, t, 1)
	if err := first.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, workStopped) {
		t.Errorf("a readiness report behind an unseen hold: %v", err)
	}
	// The worker can relinquish the window after it sees the hold.
	current, err := q.svc.currentWork(ctx, q.worker, admitted)
	if err != nil || current.Event == lease.Event {
		t.Fatalf("the hold is not in the brief: %+v, %v", current, err)
	}
	release.Event, release.Key = current.Event, secret()
	if err := q.svc.releaseWork(ctx, q.worker, release, admitted); !errors.Is(err, workStopped) {
		t.Fatalf("a readiness report on a held item answered %v", err)
	}
	release.Outcome = "paused"
	held = nil
	if err := q.svc.releaseWork(ctx, q.worker, release, func(context.Context, pgx.Tx) error {
		held = later(current.Event)
		return nil
	}); err != nil {
		t.Fatalf("a release that saw the hold: %v", err)
	}
	select {
	case word := <-held:
		if word != "conflict" {
			t.Errorf("a hold behind an unseen release answered %q", word)
		}
	case <-ctx.Done():
		t.Error("the hold behind an unseen release did not answer")
	}
}

// A refund that comes during a claim waits for it, and the next renewal refuses. One
// that came first makes the claim wait, and then there is nothing to serve.
func TestWorkLeaseRefundAndClaimTakeTurns(t *testing.T) {
	q := newQueueFixture(t)
	ctx := raceContext(t)
	var order string
	if err := q.owner.QueryRow(ctx, `SELECT id FROM portal_orders`).Scan(&order); err != nil {
		t.Fatal(err)
	}
	refund := func(tx pgx.Tx) error {
		return applyReversal(ctx, tx, &cardReversal{Order: order, Period: "acceptance", Reason: "refunded", Reference: "ch_" + secret(), Payment: "cs_test_lease", Kind: "returned", Minor: 100})
	}
	refunded := make(chan error, 1)
	checks := 0
	lease, err := q.svc.claimWork(ctx, q.worker, secret(), func(context.Context, pgx.Tx) error {
		if checks++; checks == 2 {
			tx := beginFixtureTransaction(ctx, t, q.pool)
			go func() {
				err := refund(tx)
				if err == nil {
					err = tx.Commit(ctx)
				}
				refunded <- err
			}()
			q.waiting(ctx, t, 1)
		}
		return nil
	})
	if err != nil || lease == nil {
		t.Fatalf("the claim served %+v: %v", lease, err)
	}
	if err := <-refunded; err != nil {
		t.Fatal("the refund did not follow the claim", err)
	}
	q.refuses(t, "the refund", workStopped, lease)
	q.release(t, lease, "paused")
	fixtureExec(t, q.owner, `DELETE FROM portal_charge_reversals`)

	first := beginFixtureTransaction(ctx, t, q.pool)
	if err := refund(first); err != nil {
		t.Fatal(err)
	}
	waiting := q.claimLater(ctx, q.worker, secret(), admitted)
	q.waiting(ctx, t, 1)
	q.slotFree(t, "a claim behind a refund")
	if err := first.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if got := <-waiting; got.err != nil || got.lease != nil {
		t.Fatalf("a refunded project was served: %+v, %v", got.lease, got.err)
	}
}

// Every call holds one connection, so a pool of one can make them all.
func TestWorkLeaseCallsWorkOnOneConnection(t *testing.T) {
	q := newQueueFixture(t)
	q.project(t, otherFixtureRequest, "other-workspace", otherSent)
	q.approve(t, otherFixtureRequest)
	q.target(t, otherFixtureRequest, fixtureRepository)
	q.svc.pool = singleConnectionFixturePool(t, q.browserFixture)
	// The first project waits for its confirmation, so the walk also rolls one back.
	lease := q.renew(t, q.claims(t, proposalRequestID, ""))
	if current, err := q.svc.currentWork(t.Context(), q.worker, admitted); err != nil || current.Fence != lease.Fence {
		t.Fatalf("the current window is %+v: %v", current, err)
	}
	q.release(t, lease, "customer")
	q.idle(t, "an unconfirmed project")
	if n := q.svc.pool.Stat().AcquiredConns(); n != 0 {
		t.Errorf("%d connections were not returned", n)
	}
}

// A connection that is lost anywhere in a claim ends it as unavailable. It is never an
// empty queue or a project that is passed over.
func TestWorkLeaseClaimEndsWithItsConnection(t *testing.T) {
	q := newQueueFixture(t)
	superuser := fixtureOwnerDB(t)
	for _, lost := range []struct {
		after string
		at    int32
	}{{"begin", 2}, {"portal_work_candidates($1)", 1}, {"savepoint", 1}, {"pg_advisory_xact_lock(1869820518", 1}, {"portal_request_closures", 1}, {"portal_claim_work", 2}, {"portal_current_work", 1}} {
		ctx := raceContext(t)
		blocked, resume := q.pause(t, lost.after, lost.at)
		waiting := q.claimLater(ctx, q.worker, secret(), admitted)
		reached(t, blocked, waiting)
		var ended bool
		if err := superuser.QueryRow(ctx, `SELECT count(*)=1 AND bool_and(pg_terminate_backend(pid,5000)) FROM pg_stat_activity WHERE usename='portal_runtime' AND state='idle in transaction'`).Scan(&ended); err != nil || !ended {
			t.Fatalf("the connection after %s was not ended: %v", lost.after, err)
		}
		resume()
		if got := <-waiting; got.lease != nil || !errors.Is(got.err, errTriageStorage) {
			t.Errorf("a claim whose connection ended after %s: %+v, %v", lost.after, got.lease, got.err)
		}
	}
	q.claims(t, proposalRequestID, "")
}

// Closing a gate while a claim waits for evidence refuses it, and nothing is recorded.
func TestWorkLeaseClaimRechecksItsGatesBeforeItCommits(t *testing.T) {
	q := newQueueFixture(t)
	ctx := raceContext(t)
	for _, key := range []string{"portal-work-queue", "portal-work-eligibility", ""} {
		holder := beginFixtureTransaction(ctx, t, q.owner)
		fixtureExec(t, holder, holdRequest, proposalRequestID)
		waiting := q.claimLater(ctx, q.worker, secret(), admitted)
		q.waiting(ctx, t, 1)
		setEligibilityFlags(t, q.browserFixture, without(queueFlags(), key))
		if err := holder.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		got := <-waiting
		setEligibilityFlags(t, q.browserFixture, queueFlags())
		var leases int
		if err := q.owner.QueryRow(ctx, `SELECT count(*) FROM portal_work_leases`).Scan(&leases); err != nil {
			t.Fatal(err)
		}
		if key == "" {
			if got.err != nil || got.lease == nil || leases != 1 {
				t.Errorf("a claim under unchanged gates: %+v, %v", got.lease, got.err)
			}
		} else if !errors.Is(got.err, ErrDenied) || got.lease != nil || leases != 0 {
			t.Errorf("a claim after %s closed: %+v, %v", key, got.lease, got.err)
		}
	}
}

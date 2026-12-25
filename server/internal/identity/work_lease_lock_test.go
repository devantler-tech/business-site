package identity

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// waitsForAnother returns once the transaction's session waits for a lock.
func waitsForAnother(ctx context.Context, t *testing.T, tx pgx.Tx) {
	t.Helper()
	waitForFixtureDatabaseLock(ctx, t, migrationDB(t), `SELECT EXISTS(SELECT 1 FROM pg_locks WHERE pid=$1 AND NOT granted)`, tx.Conn().PgConn().PID())
}

// inBackground runs one database call in a goroutine and returns its result. A
// cleanup registered before the caller can fail cancels the call and waits for the
// goroutine, even when the result was already read, so no fixture rollback shares a
// transaction with a call still using it.
func inBackground(ctx context.Context, t *testing.T, run func(context.Context) error) <-chan error {
	t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	result, done := make(chan error, 1), make(chan struct{})
	go func() {
		defer close(done)
		result <- run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return result
}

// commitLater commits in the background, so a test can watch the commit wait.
func commitLater(ctx context.Context, t *testing.T, tx pgx.Tx) <-chan error {
	t.Helper()
	finished := inBackground(ctx, t, tx.Commit)
	waitsForAnother(ctx, t, tx)
	return finished
}

// A refund holds its charge and then waits for the queue revision that a claim
// holds. The claim must therefore never wait for that charge: it commits, and the
// refund follows. A foreign key from the lease to the charge would make it wait.
func TestWorkLeaseClaimNeverWaitsForAnUncommittedRefund(t *testing.T) {
	db, _ := projectFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	var order, period string
	if err := db.QueryRow(ctx, `SELECT order_id,period FROM portal_order_charges WHERE state='settled'`).Scan(&order, &period); err != nil {
		t.Fatal(err)
	}
	pace := classLease{class: "pace", order: order, addon: "pace-fast", period: period}
	// Pace has no authority yet, so the claim runs below its two triggers and
	// takes the slot and the revision in their place.
	fixtureExec(t, db, withoutSelection)
	const payer = `ALTER TABLE portal_work_leases ADD CONSTRAINT portal_fixture_payer FOREIGN KEY (order_id,charge_period)
 REFERENCES portal_order_charges(order_id,period)`
	t.Cleanup(func() {
		if _, err := db.Exec(context.Background(), `ALTER TABLE portal_work_leases DROP CONSTRAINT IF EXISTS portal_fixture_payer; `+
			strings.ReplaceAll(withoutSelection, "DISABLE", "ENABLE")); err != nil {
			t.Error("restore the lease triggers", err)
		}
	})
	claimDuringRefund := func() error {
		refund, claim := beginFixtureTransaction(ctx, t, db), beginFixtureTransaction(ctx, t, db)
		if err := applyReversal(ctx, refund, &cardReversal{Order: order, Period: period, Reason: "refunded", Reference: "ch_" + secret(), Payment: "cs_test_lease", Kind: "returned", Minor: 100}); err != nil {
			t.Fatal(err)
		}
		fixtureExec(t, claim, `SET LOCAL lock_timeout='100ms'`)
		var held bool
		if err := claim.QueryRow(ctx, `SELECT public.portal_lock_work_queue_revision(revision) FROM portal_work_queue_revision`).Scan(&held); err != nil || !held {
			t.Fatal("hold the revision", err)
		}
		refunded := commitLater(ctx, t, refund)
		_, err := pace.insert(ctx, claim)
		if err == nil {
			err = claim.Commit(ctx)
		} else if rollback := claim.Rollback(ctx); rollback != nil {
			t.Fatal(rollback)
		}
		if late := <-refunded; late != nil {
			t.Fatal("the refund did not follow the claim", late)
		}
		return err
	}
	if err := claimDuringRefund(); err != nil {
		t.Fatal("the claim waited for the refund, which waits for the claim", err)
	}
	fixtureExec(t, db, `UPDATE portal_work_leases SET released_at=now(); DELETE FROM portal_charge_reversals`)
	// The control: with that key the claim waits for the refund that waits for it.
	fixtureExec(t, db, payer)
	refused(t, "55P03", "a claim with a key to its charge", claimDuringRefund())
}

// The lease leads to the evidence it needs and to nothing that a payment locks.
func TestWorkLeaseKeysLeadOnlyToEvidenceThatNeverChanges(t *testing.T) {
	_ = fixtureDB(t)
	var keys string
	if err := migrationDB(t).QueryRow(t.Context(), `SELECT string_agg(confrelid::regclass::text||':'||confdeltype::text,',' ORDER BY confrelid::regclass::text COLLATE "C")
 FROM pg_constraint WHERE conrelid='public.portal_work_leases'::regclass AND contype='f'`).Scan(&keys); err != nil ||
		keys != "portal_maintenance_authorizations:c,portal_requests:c,portal_work_approvals:c" {
		t.Fatalf("the lease keys lead to %s: %v", keys, err)
	}
}

// A release records its event in the same transaction, so its commit waits for
// the queue revision. A claim holds that revision while it waits for the released
// window. The slot decides between them before either locks the lease.
func TestWorkLeaseReleaseTakesTheSlotFirst(t *testing.T) {
	db, fence := activeWorkLeaseForRelease(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	const slot = `SELECT 1 FROM portal_work_lease_slot WHERE singleton FOR UPDATE`
	const release = `UPDATE portal_work_leases SET released_at=now() WHERE fence=$1`
	paused := func(tx pgx.Tx, fence int64) {
		fixtureExec(t, tx, `INSERT INTO portal_work_events(request_id,client_id,submission_key,kind,fence) VALUES($1,'private-client-key',$2,'paused',$3)`, proposalRequestID, secret(), fence)
	}
	holdClaim := func(tx pgx.Tx) {
		fixtureExec(t, tx, slot)
		var held bool
		if err := tx.QueryRow(ctx, `SELECT public.portal_lock_work_queue_revision(revision) FROM portal_work_queue_revision`).Scan(&held); err != nil || !held {
			t.Fatal("hold the revision", err)
		}
	}

	// A release that skips the slot is refused while a claim holds it.
	claim, skipped := beginFixtureTransaction(ctx, t, db), beginFixtureTransaction(ctx, t, db)
	holdClaim(claim)
	_, err := skipped.Exec(ctx, release, fence)
	refused(t, "55P03", "a release that skipped the slot", err)
	if err := errors.Join(skipped.Rollback(ctx), claim.Rollback(ctx)); err != nil {
		t.Fatal(err)
	}

	// With the slot first, the claim waits and is then refused as out of date.
	ordered, waiting := beginFixtureTransaction(ctx, t, db), beginFixtureTransaction(ctx, t, db)
	fixtureExec(t, ordered, slot)
	fixtureExec(t, ordered, release, fence)
	paused(ordered, fence)
	claimed := inBackground(ctx, t, func(ctx context.Context) error {
		_, err := insertFixtureWorkLease(ctx, waiting, "fictional-work-successor", secret(), time.Minute)
		return err
	})
	waitsForAnother(ctx, t, waiting)
	if err := ordered.Commit(ctx); err != nil {
		t.Fatal("the release did not commit under a waiting claim", err)
	}
	refused(t, "55000", "a claim selected before the release", <-claimed)
	if err := waiting.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	// A renewal releases, claims and records in one transaction. Its own revision
	// lock admits its own event, even while another writer waits to commit.
	first, err := insertFixtureWorkLease(ctx, db, "fictional-worker", secret(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	renewal, writer := beginFixtureTransaction(ctx, t, db), beginFixtureTransaction(ctx, t, db)
	fixtureExec(t, renewal, slot)
	fixtureExec(t, renewal, release, first)
	next, err := insertFixtureWorkLease(ctx, renewal, "fictional-worker", secret(), time.Minute)
	if err != nil {
		t.Fatal("renew in one transaction", err)
	}
	fixtureExec(t, writer, `INSERT INTO portal_memberships(issuer,subject,client_id,role) VALUES('https://fixture.invalid','bystander','other-workspace','client')`)
	written := commitLater(ctx, t, writer)
	paused(renewal, next)
	if err := errors.Join(renewal.Commit(ctx), <-written); err != nil {
		t.Fatal("a renewal and another writer did not both commit", err)
	}

	// The control: without the rule both wait, each for the other.
	var guard string
	if err := db.QueryRow(ctx, `SELECT pg_get_functiondef('public.portal_guard_work_lease_release()'::regprocedure)`).Scan(&guard); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := db.Exec(context.Background(), guard); err != nil {
			t.Error("restore the release guard", err)
		}
	})
	const rule = `PERFORM 1 FROM public.portal_work_lease_slot WHERE singleton FOR UPDATE NOWAIT;`
	if strings.Count(guard, rule) != 1 {
		t.Fatal("the release guard does not take the slot once")
	}
	fixtureExec(t, db, strings.Replace(guard, rule, "", 1))
	claim, skipped = beginFixtureTransaction(ctx, t, db), beginFixtureTransaction(ctx, t, db)
	holdClaim(claim)
	fixtureExec(t, claim, `SET LOCAL lock_timeout='100ms'`)
	fixtureExec(t, skipped, release, next)
	paused(skipped, next)
	released := commitLater(ctx, t, skipped)
	_, err = insertFixtureWorkLease(ctx, claim, "fictional-work-successor", secret(), time.Minute)
	refused(t, "55P03", "a claim while an unordered release waits for it", err)
	if err := errors.Join(claim.Rollback(ctx), <-released); err != nil {
		t.Fatal(err)
	}
}

// A claim that waited is dated after its wait, so it is judged at that moment.
func TestWorkLeaseIsDatedAfterItWaited(t *testing.T) {
	db, project := projectFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	writer, claim := beginFixtureTransaction(ctx, t, db), beginFixtureTransaction(ctx, t, db)
	fixtureExec(t, writer, `SET CONSTRAINTS ALL IMMEDIATE`)
	fixtureExec(t, writer, `UPDATE portal_requests SET submitted_at=submitted_at`)
	var fence int64
	claimed := inBackground(ctx, t, func(ctx context.Context) (err error) {
		fence, err = project.insert(ctx, claim)
		return err
	})
	waitsForAnother(ctx, t, claim)
	var waited time.Time
	if err := db.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&waited); err != nil {
		t.Fatal(err)
	}
	if err := writer.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-claimed; err != nil {
		t.Fatal("the claim did not follow the abandoned change", err)
	}
	var acquired time.Time
	if err := claim.QueryRow(ctx, `SELECT acquired_at FROM portal_work_leases WHERE fence=$1`, fence).Scan(&acquired); err != nil || acquired.Before(waited) {
		t.Fatalf("the lease is dated %s, before its wait ended at %s: %v", acquired, waited, err)
	}
}

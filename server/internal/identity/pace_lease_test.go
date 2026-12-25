package identity

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestPaceLeaseKeepsItsFundedProjectAcrossRenewals(t *testing.T) {
	b, feature, order := paidPaceFixture(t)
	triageSignIn(t, b, "pace-lease-operator", "operator-workspace", "operator")
	q := &queueFixture{
		browserFixture: b,
		owner:          migrationDB(t),
		operator:       authenticateExistingMember(t, b, "pace-lease-operator"),
		worker:         fixtureWorker(b, "fictional-pace-worker"),
	}
	ctx := t.Context()
	worker := q.actor(t)
	now := time.Now().UTC()
	month := monthPeriod(billingMonth("card", now))
	cancelAt := now.Add(5 * time.Minute).Truncate(time.Microsecond)
	q.target(t, proposalRequestID, fixtureRepository)
	q.target(t, feature, "devantler-tech/fictional-unrelated-feature")
	fixtureExec(t, q.owner, `UPDATE portal_orders SET collection='card' WHERE id=$1`, order)
	fixtureExec(t, q.owner, `INSERT INTO portal_order_ends(order_id,last_month,source)
	VALUES($1,($2||'-01')::date,'stripe')`, order, month)
	fixtureExec(t, q.owner, `INSERT INTO portal_card_cancellations(subscription_id,order_id,cancel_at)
	VALUES('sub_fixture_work_lease',$1,$2)`, order, cancelAt)

	var issued int64
	if err := q.owner.QueryRow(ctx, `SELECT issued_fence FROM portal_work_lease_slot WHERE singleton`).Scan(&issued); err != nil {
		t.Fatal(err)
	}
	claim := func(key string, revision int64, want string) {
		t.Helper()
		var got string
		err := b.pool.QueryRow(ctx, `SELECT public.portal_claim_work($1,$2,'pace',$3,NULL,NULL,NULL,$4,$5)`,
			worker, key, feature, revision, issued).Scan(&got)
		if err != nil || got != want {
			t.Fatalf("Pace claim answered %q, want %q: %v", got, want, err)
		}
	}
	unfunded := fixtureQueueRevision(ctx, t, b.pool)
	claim(secret(), unfunded, "stale")
	seedPaceSettlement(t, b, order, month, now.Add(-time.Hour), 59_900)
	claim(secret(), unfunded, "stale")
	claim(secret(), fixtureQueueRevision(ctx, t, b.pool), "stale")
	q.releaseFeature(t, "recorded", feature, 0)
	claimKey := secret()
	claim(claimKey, fixtureQueueRevision(ctx, t, b.pool), "recorded")
	claim(claimKey, fixtureQueueRevision(ctx, t, b.pool), "recorded")

	expectBinding := func() (int64, int64) {
		t.Helper()
		var fence, turn int64
		var repository, payer, addon, period string
		var expires time.Time
		err := q.owner.QueryRow(ctx, `SELECT fence,turn,repository,order_id,addon_id,charge_period,expires_at
		FROM portal_work_leases WHERE actor_key=$1 ORDER BY fence DESC LIMIT 1`, worker).
			Scan(&fence, &turn, &repository, &payer, &addon, &period, &expires)
		if err != nil || repository != fixtureRepository || payer != order || addon != "pace-slow" || period != month ||
			expires.After(cancelAt) || !expires.After(now) {
			t.Fatalf("Pace window did not bind its paid project up to cancellation: %q, %q, %q, %q, %s: %v",
				repository, payer, addon, period, expires, err)
		}
		return fence, turn
	}
	fence, turn := expectBinding()
	other, err := workActor(fixtureWorker(b, "another-fictional-worker"))
	if err != nil {
		t.Fatal(err)
	}
	if leaked, err := readWorkLease(ctx, b.pool, other); err != nil || leaked != nil {
		t.Fatal("another worker could read the Pace window", err)
	}
	renew := func(fence, seen, revision int64, want string) {
		t.Helper()
		var got string
		err := b.pool.QueryRow(ctx, `SELECT public.portal_renew_work($1,$2,$3,$4,'Fictional checkpoint',$5)`,
			worker, fence, secret(), seen, revision).Scan(&got)
		if err != nil || got != want {
			t.Fatalf("Pace renewal answered %q, want %q: %v", got, want, err)
		}
	}
	renew(fence, 0, fixtureQueueRevision(ctx, t, b.pool), "recorded")
	next, sameTurn := expectBinding()
	if next != fence+1 || turn != sameTurn {
		t.Fatal("renewing changed the turn or missed a fence")
	}
	held, err := readWorkLease(ctx, b.pool, worker)
	if err != nil || held == nil {
		t.Fatal("read the renewed Pace window", err)
	}
	reportReady := func(db queryRower, repository string, revision int64, want string) {
		t.Helper()
		var got string
		err := db.QueryRow(ctx, `SELECT public.portal_release_work_checked($1,$2,$3,$4,'ready','Fictional review',$5,$6)`,
			worker, next, secret(), held.Event, "https://github.com/"+repository+"/pull/1", revision).Scan(&got)
		if err != nil || got != want {
			t.Fatalf("Pace readiness report answered %q, want %q: %v", got, want, err)
		}
	}
	trial(t, b.pool, func(tx pgx.Tx) {
		revision := fixtureQueueRevision(ctx, t, tx)
		reportReady(tx, "devantler-tech/fictional-unrelated-feature", revision, "conflict")
		reportReady(tx, fixtureRepository, revision, "recorded")
	})

	revision := fixtureQueueRevision(ctx, t, b.pool)
	q.target(t, proposalRequestID, "devantler-tech/fictional-moved-project")
	renew(next, held.Event, revision, "stale")
	renew(next, held.Event, fixtureQueueRevision(ctx, t, b.pool), "stopped")
	q.target(t, proposalRequestID, fixtureRepository)
	fixtureExec(t, q.owner, `INSERT INTO portal_charge_reversals(order_id,period,reason,reference)
	VALUES($1,$2,'disputed','du_fixture_work_lease')`, order, month)
	renew(next, held.Event, fixtureQueueRevision(ctx, t, b.pool), "stopped")
	reportReady(b.pool, fixtureRepository, fixtureQueueRevision(ctx, t, b.pool), "stopped")
	still, _ := expectBinding()
	if still != next {
		t.Fatal("a refused renewal issued another fence")
	}
}

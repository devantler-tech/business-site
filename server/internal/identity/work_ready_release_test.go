package identity

import (
	"errors"
	"testing"
)

func TestWorkLeaseReadyRequiresCurrentAuthority(t *testing.T) {
	t.Run("a refunded project can pause only", func(t *testing.T) {
		q := newQueueFixture(t)
		lease := q.claims(t, proposalRequestID, "")
		fixtureExec(t, q.owner, `INSERT INTO portal_charge_reversals(order_id,period,reason,reference)
 SELECT order_id,period,'refunded','ch_fixture' FROM portal_order_charges`)
		assertReadyStoppedAndCanPause(t, q, lease)
	})
	t.Run("a newer approval invalidates the old fence", func(t *testing.T) {
		q := newQueueFixture(t)
		lease := q.claims(t, proposalRequestID, "")
		q.approve(t, proposalRequestID)
		assertReadyStoppedAndCanPause(t, q, lease)
	})
	t.Run("a maintenance revocation blocks readiness", func(t *testing.T) {
		q, _, fix := newFixQueueFixture(t)
		lease := q.claims(t, proposalRequestID, fix)
		fixtureExec(t, q.owner, `INSERT INTO portal_maintenance_revocations
 (request_id,client_id,authorization_id,operator_incarnation)
 SELECT request_id,client_id,authorization_id,operator_incarnation
 FROM portal_maintenance_authorizations`)
		assertReadyStoppedAndCanPause(t, q, lease)
	})
}

func assertReadyStoppedAndCanPause(t *testing.T, q *queueFixture, lease *workLease) {
	t.Helper()
	ctx := t.Context()
	release := workRelease{Fence: lease.Fence, Event: lease.Event, Key: secret(), Outcome: "ready", Note: "Fictional review candidate"}
	if err := q.svc.releaseWork(ctx, q.worker, release, admitted); !errors.Is(err, workStopped) {
		t.Errorf("a readiness report after authority ended returned %v", err)
	}
	var untouched bool
	if err := q.owner.QueryRow(ctx, `SELECT released_at IS NULL AND NOT EXISTS (
   SELECT 1 FROM portal_work_events WHERE fence=$1
 ) FROM portal_work_leases WHERE fence=$1`, lease.Fence).Scan(&untouched); err != nil || !untouched {
		t.Fatalf("the refused report changed the lease or recorded progress: %t, %v", untouched, err)
	}
	release.Outcome = "paused"
	if err := q.svc.releaseWork(ctx, q.worker, release, admitted); err != nil {
		t.Fatalf("the same worker could not pause the open window: %v", err)
	}
}

func TestWorkLeaseReadyRequiresAnExactCheck(t *testing.T) {
	q, _, fix := newFixQueueFixture(t)
	ctx := t.Context()
	lease := q.claims(t, proposalRequestID, fix)
	worker := q.actor(t)
	ready := workRelease{Fence: lease.Fence, Event: lease.Event, Key: secret(), Outcome: "ready", Note: "Fictional review candidate"}
	var answer string
	if err := q.pool.QueryRow(ctx, `SELECT public.portal_release_work($1,$2,$3,$4,'ready',$5,NULL)`,
		worker, lease.Fence, ready.Key, lease.Event, ready.Note).Scan(&answer); err != nil || answer != "stopped" {
		t.Fatalf("the old release call recorded readiness without a fresh check: %q, %v", answer, err)
	}
	if err := q.pool.QueryRow(ctx, `SELECT public.portal_release_work_checked($1,$2,$3,$4,'ready',$5,NULL,revision-1)
   FROM portal_work_queue_revision`, worker, lease.Fence, ready.Key, lease.Event, ready.Note).Scan(&answer); err != nil || answer != "stale" {
		t.Fatalf("a stale readiness check answered %q: %v", answer, err)
	}
	ready.Reference = "https://github.com/devantler-tech/another/pull/42"
	if err := q.svc.releaseWork(ctx, q.worker, ready, admitted); !errors.Is(err, errOperatorInput) {
		t.Fatalf("a delivery from another repository answered %v", err)
	}
	ready.Reference = "https://github.com/" + fixtureRepository + "/pull/42"
	if err := q.svc.releaseWork(ctx, q.worker, ready, admitted); err != nil {
		t.Fatalf("current readiness was refused: %v", err)
	}
	// The same receipt is available after the worker releases the lease.
	if err := q.svc.releaseWork(ctx, q.worker, ready, admitted); err != nil {
		t.Fatalf("an exact replay was refused: %v", err)
	}
}

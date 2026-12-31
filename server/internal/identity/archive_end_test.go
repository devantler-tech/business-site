package identity

import (
	"context"
	"testing"
	"time"
)

func TestRetentionStripeEndedWithoutScheduledCancellation(t *testing.T) {
	b, _ := subscribedCardOrderWith(t, 0)
	last := time.Now().UTC().AddDate(0, 0, -62)
	mustSend(t, b, "evt_stop", "customer.subscription.deleted", map[string]any{"id": "sub_1", "ended_at": last.Unix()})
	var active bool
	if err := b.pool.QueryRow(t.Context(), "SELECT "+activeWorkspaceBilling+" FROM portal_orders o").Scan(&active); err != nil || active {
		t.Fatalf("Stripe already ended this subscription: active=%v, %v", active, err)
	}
}

// A purge, a hosting change and a lease all touch the same project as
// archiving. Inspect the transaction before rolling the operation back.
func TestRetentionProjectLocksBeforeWorkspaceChanges(t *testing.T) {
	billingFixture(t)
	owner := migrationDB(t)
	const workspace = "private-client-key"
	const actor = "'actor','operator','11111111-1111-4111-8111-111111111111'"
	const bounds = "now(),now()+interval '1 day'"
	for name, call := range map[string]string{
		"purge":       "portal_purge_closed_workspace($2,now(),'actor','operator','test')",
		"hosting":     "portal_record_hosting_period($1," + actor + ",'period','acceptance'," + bounds + ")",
		"revise":      "portal_revise_hosting_period($1," + actor + ",'period',1,'cancelled'," + bounds + ")",
		"maintenance": "portal_lock_maintenance_decision($1,$2," + actor + ",'period',1)",
		"lease":       "portal_lock_work_slot($1,$2,NULL,NULL)",
	} {
		t.Run(name, func(t *testing.T) {
			tx := beginFixtureTransaction(t.Context(), t, owner)
			fixtureExec(t, tx, "SELECT $1::text,$2::text,public."+call, proposalRequestID, workspace)
			checkRetentionLock(t, tx)
		})
	}
}

func checkRetentionLock(t *testing.T, tx queryRower) {
	t.Helper()
	var locked bool
	if err := tx.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM pg_locks WHERE pid=pg_backend_pid()
  AND classid=1869820518 AND objid=hashtext($1)::oid AND granted)`, proposalRequestID).Scan(&locked); err != nil || !locked {
		t.Fatalf("missed the project lock: %v", err)
	}
}

func TestRetentionClosesWaitingFeaturesUnderTheProjectLock(t *testing.T) {
	paidPaceFixture(t)
	tx := beginFixtureTransaction(t.Context(), t, migrationDB(t))
	fixtureExec(t, tx, `INSERT INTO portal_order_ends(order_id,last_month,source)
 SELECT id,date_trunc('month',now())-interval '2 months','stripe' FROM portal_orders`)
	if err := closeWaitingFeatures(t.Context(), tx, time.Now()); err != nil {
		t.Fatal(err)
	}
	checkRetentionLock(t, tx)
}

func TestRetentionWorkspaceChangesWhileWaitingForProject(t *testing.T) {
	b := billingFixture(t)
	op := enroll(t, b.svc, b.f, "workspace-reviewer", "operator-workspace", "operator")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	owner := migrationDB(t)
	hold := blockFixtureProposalWrite(ctx, t, owner)
	done := make(chan error, 1)
	var archived bool
	go func() {
		done <- b.pool.QueryRow(ctx, `SELECT public.portal_archive_workspace($1,$2,$3,'private-client-key',null)`,
			op.issuer, op.subject, op.membershipIncarnation).Scan(&archived)
	}()
	waitForFixtureProposalWrite(ctx, t, owner, proposalRequestID)
	seedTriageRequest(t, b, otherFixtureRequest, "A second project", time.Now())
	if err := hold.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil || archived {
		t.Fatalf("archived a project that was never locked: %v, %v", archived, err)
	}
}

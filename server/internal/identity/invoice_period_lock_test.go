package identity

import (
	"context"
	"testing"
	"time"
)

func TestInvoicePeriodsWaitForConcurrentWithdrawal(t *testing.T) {
	b := billingFixture(t)
	placeInvoiceOrder(t, b)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	tx := blockFixtureProposalWrite(ctx, t, b.pool)
	if _, err := tx.Exec(ctx, `INSERT INTO portal_order_withdrawals(order_id,client_issuer,client_subject)
 SELECT id,client_issuer,client_subject FROM portal_orders WHERE request_id=$1`, proposalRequestID); err != nil {
		t.Fatal(err)
	}

	finished := make(chan error, 1)
	go func() { finished <- b.svc.recordDueCharges(ctx, time.Now()) }()
	waitForFixtureProposalWrite(ctx, t, migrationDB(t), proposalRequestID)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if states := chargeStates(t, b); len(states) != 0 {
		t.Fatalf("new charges were recorded for a withdrawn order: %v", states)
	}
}

package identity

import (
	"context"
	"testing"
	"time"
)

// The customer already saw a successful withdrawal. There is no second POST
// and no unprocessed webhook to prompt another call to Stripe.
func TestCardWorkerRetriesCommittedWithdrawal(t *testing.T) {
	b, fake := subscribedCardOrder(t)
	fake.mu.Lock()
	fake.failCancel, fake.failExpire = true, true
	fake.mu.Unlock()
	withdraw(t, b)
	check := func(want int) {
		t.Helper()
		var count int
		err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_withdrawal_cancellations WHERE subscription_id='sub_1'`).Scan(&count)
		if err != nil || count != want {
			t.Fatalf("found %d confirmed withdrawal ends, want %d: %v", count, want, err)
		}
	}
	check(0)
	fake.mu.Lock()
	fake.failExpire = false
	fake.mu.Unlock()
	// The production worker runs a pass at startup, before the first tick.
	ctx, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	b.svc.RunCardPace(ctx)
	check(1)
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.expired) != 2 || fake.expired[1] != "cs_test_1" {
		t.Fatalf("open withdrawn checkout was not retried: %v", fake.expired)
	}
}

type stalledCardCancellation struct {
	StripeAPI
	attempted bool
}

func (s *stalledCardCancellation) CancelSubscriptionAt(ctx context.Context, _ string, _ time.Time) (time.Time, error) {
	s.attempted = true
	<-ctx.Done()
	return time.Time{}, ctx.Err()
}

func TestCardWorkerExpiresWithdrawnPageEvenWhenCancellationTimesOut(t *testing.T) {
	b, fake := subscribedCardOrder(t)
	fake.mu.Lock()
	fake.failCancel, fake.failExpire = true, true
	fake.mu.Unlock()
	withdraw(t, b)
	cfg := *b.svc.cardBilling()
	slow := &stalledCardCancellation{StripeAPI: cfg.Stripe}
	cfg.Stripe = slow
	if err := b.svc.EnableCardBilling(cfg); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	fake.failExpire = false
	fake.mu.Unlock()
	if err := b.svc.retryCardEnds(t.Context(), 250*time.Millisecond); err == nil || !slow.attempted {
		t.Fatal("expected a timed-out cancellation")
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.expired) != 2 || fake.expired[1] != "cs_test_1" {
		t.Fatalf("the stalled subscription blocked payment page expiry: %v", fake.expired)
	}
}

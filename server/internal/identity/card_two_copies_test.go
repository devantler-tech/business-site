package identity

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"
)

// meetingProvider lets two copies of the portal ask Stripe for the same ending
// at the same time: the first waits for the second. A copy that is held back
// before it reaches Stripe never comes, so the wait is short.
type meetingProvider struct {
	StripeAPI
	fake *fakeStripe
	met  chan struct{}

	mu      sync.Mutex
	arrived int
	ending  sync.Mutex // Stripe ends a subscription for one request at a time
}

func (p *meetingProvider) meet() {
	p.mu.Lock()
	p.arrived++
	if p.arrived == 2 {
		close(p.met)
	}
	p.mu.Unlock()
	select {
	case <-p.met:
	case <-time.After(300 * time.Millisecond):
	}
}

func (p *meetingProvider) CancelSubscriptionNow(ctx context.Context, subscription string) (time.Time, error) {
	p.meet()
	p.ending.Lock()
	defer p.ending.Unlock()
	confirmed, err := p.StripeAPI.CancelSubscriptionNow(ctx, subscription)
	if err == nil {
		// The other request finds a subscription that has already ended.
		p.fake.mu.Lock()
		p.fake.ended = confirmed.Unix()
		p.fake.mu.Unlock()
	}
	return confirmed, err
}

func (p *meetingProvider) CancelSubscriptionAt(ctx context.Context, subscription string, at time.Time) (time.Time, error) {
	p.meet()
	return p.StripeAPI.CancelSubscriptionAt(ctx, subscription, at)
}

func (p *meetingProvider) RemoveSubscriptionAddon(ctx context.Context, subscription, addon string) error {
	p.meet()
	return p.StripeAPI.RemoveSubscriptionAddon(ctx, subscription, addon)
}

// TestCardEventsCountOnceForTwoCopies delivers every event of a paid order twice
// at the same moment, as Stripe may do while two copies of the portal run.
// Payments, invoices and emails must be those of single deliveries.
func TestCardEventsCountOnceForTwoCopies(t *testing.T) {
	want := paidOrderAfterEvents(t, 1)
	if got := paidOrderAfterEvents(t, 2); got != want {
		t.Errorf("delivered twice at once:\n got %s\nwant %s", got, want)
	}
}

func paidOrderAfterEvents(t *testing.T, deliveries int) string {
	t.Helper()
	b, _ := cardOrderFixture(t, 375000, 12500)
	placeCardOrder(t, b)
	order, owner := orderID(t, b), migrationDB(t)
	renewal := firstOfNextMonth(time.Now()).Add(3 * time.Hour)
	for _, event := range []struct {
		id, kind string
		object   map[string]any
	}{
		{"evt_paid", "checkout.session.completed", paidSession(375000, "dkk")},
		{"evt_sub", "checkout.session.completed", map[string]any{
			"id": "cs_test_2", "mode": "subscription", "payment_status": "no_payment_required", "subscription": "sub_1"}},
		{"evt_month", "invoice.paid", map[string]any{
			"id": "in_1", "billing_reason": "subscription_cycle", "amount_paid": 12500, "currency": "dkk", "created": renewal.Unix(),
			"parent": map[string]any{"subscription_details": map[string]any{
				"subscription": "sub_1", "metadata": map[string]string{"portal_order": order}}}}},
	} {
		// Hold the events back until every delivery is about to be recorded.
		hold, err := owner.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if _, err = hold.Exec(t.Context(), `LOCK TABLE portal_stripe_events IN SHARE ROW EXCLUSIVE MODE`); err != nil {
			t.Fatal(err)
		}
		var sent sync.WaitGroup
		for range deliveries {
			sent.Go(func() {
				if status := sendEvent(t, b, event.id, event.kind, event.object, webhookSecret); status != http.StatusOK {
					t.Errorf("%s answered %d", event.id, status)
				}
			})
		}
		waiting := 0
		for deadline := time.Now().Add(10 * time.Second); waiting < deliveries && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			if err = owner.QueryRow(t.Context(), `SELECT count(*) FROM pg_locks WHERE relation='portal_stripe_events'::regclass AND NOT granted`).Scan(&waiting); err != nil {
				break
			}
		}
		if releaseErr := hold.Rollback(t.Context()); err != nil || releaseErr != nil || waiting != deliveries {
			t.Fatalf("%s: %d of %d deliveries met: %v %v", event.id, waiting, deliveries, err, releaseErr)
		}
		sent.Wait()
	}
	var events, charges, mails, invoices, money string
	if err := owner.QueryRow(t.Context(), `SELECT
 (SELECT string_agg(id,' ' ORDER BY id) FROM portal_stripe_events),
 (SELECT string_agg(period||' '||gross_minor||' '||state||' '||provider_ref,'; ' ORDER BY period) FROM portal_order_charges),
 (SELECT string_agg(kind,' ' ORDER BY kind) FROM portal_mail_outbox),
 (SELECT count(*)::text FROM portal_invoice_mails),
 (SELECT count(*)::text FROM portal_card_money)`).Scan(&events, &charges, &mails, &invoices, &money); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("events: %s; charges: %s; mails: %s; invoice mails: %s; money: %s", events, charges, mails, invoices, money)
}

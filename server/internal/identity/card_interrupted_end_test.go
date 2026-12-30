package identity

import (
	"context"
	"sync"
	"testing"
	"time"
)

// endingProvider stops one kind of request before Stripe sees it, or loses the
// reply after Stripe has done it.
type endingProvider struct {
	StripeAPI
	fake *fakeStripe
	cut  string
	hit  bool
}

func (p *endingProvider) at(point string) bool {
	if p.hit || p.cut != point {
		return false
	}
	p.hit = true
	return true
}

func (p *endingProvider) CancelSubscriptionNow(ctx context.Context, subscription string) (time.Time, error) {
	if p.at("before the end") {
		return time.Time{}, context.Canceled
	}
	confirmed, err := p.StripeAPI.CancelSubscriptionNow(ctx, subscription)
	if err == nil && p.at("after the end") {
		// The next try finds a subscription that has already ended.
		p.fake.mu.Lock()
		p.fake.ended = confirmed.Unix()
		p.fake.mu.Unlock()
		return time.Time{}, context.DeadlineExceeded
	}
	return confirmed, err
}

func (p *endingProvider) CancelSubscriptionAt(ctx context.Context, subscription string, at time.Time) (time.Time, error) {
	if p.at("before the end") {
		return time.Time{}, context.Canceled
	}
	confirmed, err := p.StripeAPI.CancelSubscriptionAt(ctx, subscription, at)
	if err == nil && p.at("after the end") {
		return time.Time{}, context.DeadlineExceeded
	}
	return confirmed, err
}

func (p *endingProvider) RemoveSubscriptionAddon(ctx context.Context, subscription, addon string) error {
	if p.at("before the end") {
		return context.Canceled
	}
	err := p.StripeAPI.RemoveSubscriptionAddon(ctx, subscription, addon)
	if err == nil && p.at("after the end") {
		return context.DeadlineExceeded
	}
	return err
}

type endingResult struct {
	cancellations, withdrawalEnds, removals, removedAtStripe, mails int
	cancelAt                                                        int64
}

// TestCardWorkerFinishesAnInterruptedEnd stops every kind of ending before and
// after its call to Stripe. A new process, or two at once, must then reach the
// result of an undisturbed run, without anybody asking again.
func TestCardWorkerFinishesAnInterruptedEnd(t *testing.T) {
	for _, path := range []string{"monthly payment", "add-on", "withdrawal", "withdrawal after a charge"} {
		t.Run(path, func(t *testing.T) {
			var want endingResult
			for _, cut := range []string{"", "before the end", "after the end"} {
				got := finishInterruptedEnd(t, path, cut, 1)
				if cut == "" {
					want = got
				} else if got != want {
					t.Errorf("stopped %s: %+v, undisturbed: %+v", cut, got, want)
				}
			}
			if got := finishInterruptedEnd(t, path, "before the end", 2); got != want {
				t.Errorf("finished by two copies: %+v, undisturbed: %+v", got, want)
			}
		})
	}
}

func finishInterruptedEnd(t *testing.T, path, cut string, copies int) endingResult {
	t.Helper()
	b, fake := emailCardOrder(t)
	mustSend(t, b, "evt_sub", "checkout.session.completed", map[string]any{
		"id": "cs_test_2", "mode": "subscription", "payment_status": "no_payment_required", "subscription": "sub_1"})
	fake.mu.Lock()
	fake.items = map[string][]string{"sub_1": {"email"}}
	fake.mu.Unlock()
	cfg := *b.svc.cardBilling()
	api := &endingProvider{StripeAPI: cfg.Stripe, fake: fake, cut: cut}
	cfg.Stripe = api
	if path == "withdrawal after a charge" {
		_, _, first := withdrawal(t, b)
		cfg.Now = func() time.Time { return first.Add(time.Hour) }
		fake.mu.Lock()
		fake.cancelTime = cfg.Now()
		fake.mu.Unlock()
	}
	if err := b.svc.EnableCardBilling(cfg); err != nil {
		t.Fatal(err)
	}
	switch path {
	case "monthly payment":
		form := clientEndForm(t, b, "en", cfg.Now().UTC().Format("2006-01"))
		if status, _, _ := b.request("POST", clientEndPath, form, b.site.URL); status != 303 {
			t.Fatalf("monthly end returned %d", status)
		}
	case "add-on":
		form, _ := addonEndForm(t, b, "email")
		if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/addon-end", form, b.site.URL); status != 303 {
			t.Fatalf("add-on end returned %d", status)
		}
	default:
		withdraw(t, b)
	}
	if api.hit != (cut != "") {
		t.Fatalf("the stop %q was not reached", cut)
	}
	if copies > 1 {
		cfg.Stripe = &meetingProvider{StripeAPI: api, fake: fake, met: make(chan struct{})}
	}
	var running sync.WaitGroup
	for range copies {
		worker := New(b.pool, b.f.broker, b.flags.NewClient())
		if err := worker.EnableCardBilling(cfg); err != nil {
			t.Fatal(err)
		}
		running.Go(func() {
			for range 2 {
				if err := worker.syncCardRecovery(t.Context()); err != nil {
					t.Error(err)
				}
			}
		})
	}
	running.Wait()
	var got endingResult
	if err := b.pool.QueryRow(t.Context(), `SELECT
 (SELECT count(*) FROM portal_card_cancellations),
 (SELECT count(*) FROM portal_withdrawal_cancellations),
 (SELECT count(*) FROM portal_addon_removals),
 (SELECT count(*) FROM portal_mail_outbox),
 coalesce((SELECT extract(epoch FROM cancel_at)::bigint FROM portal_card_cancellations),
          (SELECT extract(epoch FROM cancel_at)::bigint FROM portal_withdrawal_cancellations),0)`).
		Scan(&got.cancellations, &got.withdrawalEnds, &got.removals, &got.mails, &got.cancelAt); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	got.removedAtStripe = len(fake.removed)
	if got.cancellations+got.withdrawalEnds+got.removals != 1 {
		t.Fatalf("the ending is not confirmed once: %+v", got)
	}
	return got
}

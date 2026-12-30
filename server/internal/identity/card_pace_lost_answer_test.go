package identity

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/stripe"
)

// paceSubscription answers like Stripe: it makes a change only on the bill the
// change starts from, and it remembers the last change it made.
type paceSubscription struct {
	bill      []stripe.Line
	agreement string
	loseReply bool
}

func (s *paceSubscription) apply(change stripe.PaceChange) error {
	same := func(lines []stripe.Line) bool {
		return slices.EqualFunc(s.bill, lines, func(a, b stripe.Line) bool { return a.Addon == b.Addon && a.AmountMinor == b.AmountMinor })
	}
	if change.Agreement == s.agreement && same(change.After) {
		return nil
	}
	if change.Confirm || !same(change.Before) {
		return stripe.ErrPaceSubscriptionChanged
	}
	s.bill, s.agreement = change.After, change.Agreement
	if s.loseReply {
		s.loseReply = false
		return errors.New("the provider reply was lost")
	}
	return nil
}

// Stripe adds Pace and its answer is lost. The customer ends Pace before the
// next try, and must not be charged for it at the renewal.
func TestCardPaceEndsAfterALostAnswer(t *testing.T) {
	b, recorder, clock, renewal := openCardPaceFixture(t)
	order := orderID(t, b)
	subscription := &paceSubscription{bill: []stripe.Line{{AmountMinor: 12500}}, loseReply: true}
	recorder.apply = subscription.apply
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-slow"))
	awaitReceiptFixture(t, order)
	acknowledgeFixturePace(t, b, order)
	var start string
	if err := b.pool.QueryRow(t.Context(), `SELECT change_id FROM portal_card_pace_intents WHERE order_id=$1`, order).Scan(&start); err != nil {
		t.Fatal(err)
	}
	*clock = renewal.Add(-48 * time.Hour)
	if err := b.svc.SyncCardPace(t.Context()); err == nil || len(subscription.bill) != 2 {
		t.Fatalf("the lost answer was not reported: %v", err)
	}
	assertCardPaceApplication(t, b, start, false)

	*clock = clock.Add(time.Second)
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-none"))
	var ending string
	if err := b.pool.QueryRow(t.Context(), `SELECT id FROM portal_pace_agreements WHERE addon_id=$1 AND effective_month=$2`,
		endPaceID, renewal).Scan(&ending); err != nil {
		t.Fatal("Pace does not end at the next renewal", err)
	}
	if err := b.svc.SyncCardPace(t.Context()); err == nil {
		t.Fatal("the ending was confirmed on a bill that Stripe does not have")
	}
	assertCardPaceApplication(t, b, start, true)
	assertCardPaceApplication(t, b, ending, false)
	syncCardPaceTwice(t, b)
	assertCardPaceApplication(t, b, ending, true)
	if len(subscription.bill) != 1 || subscription.agreement != ending {
		t.Fatalf("Stripe still charges for Pace: %+v", subscription.bill)
	}
}

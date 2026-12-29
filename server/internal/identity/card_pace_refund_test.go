package identity

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestCardPaceRefundNoticeEndsWhenStripeHasReturnedAllOfPace(t *testing.T) {
	b, recorder, clock, renewal, order := startedCardPaceFixture(t)
	payFixtureMonth(t, b, clock, order, renewal, 62500)
	withdrawFixturePace(t, b)
	// Stripe has not yet removed the withdrawn Pace at the next renewal.
	next := renewal.AddDate(0, 1, 0)
	payFixtureMonth(t, b, clock, order, next, 62500)
	// The refund check uses the database clock, not the simulated renewal date.
	fixtureExec(t, migrationDB(t), `UPDATE portal_pace_withdrawals SET withdrawn_at=clock_timestamp()-interval '1 second'`)
	b.signOut()
	configureOperatorBrowser(t, b)
	for _, refund := range []struct {
		event      string
		month      time.Time
		total      int64
		wantNotice bool
	}{
		{"evt_first", renewal, 50000, true},
		{"evt_part", next, 49999, true},
		{"evt_full", next, 50000, false},
		{"evt_older", next, 25000, false},
	} {
		period := refund.month.Format("200601")
		recorder.server.mu.Lock()
		recorder.server.intents["pi_"+period] = "in_plan_renewal_" + period
		recorder.server.mu.Unlock()
		charge := map[string]any{"id": "ch_" + period, "payment_intent": "pi_" + period, "amount_refunded": refund.total}
		if status := sendEventAt(t, b, "/portal/stripe/webhook", refund.event, "charge.refunded", charge, webhookSecret, *clock); status != http.StatusOK {
			t.Fatalf("%s returned %d", refund.event, status)
		}
		for lang, notice := range map[string]string{"en": "Refund what was paid for Pace", "da": "Tilbagebetal det, der er betalt for Pace"} {
			page := mustPage(t, b, "/portal/operator/requests/"+proposalRequestID+"?lang="+lang)
			if strings.Contains(page, notice) != refund.wantNotice {
				t.Errorf("%s after %s: want Pace refund notice = %t", lang, refund.event, refund.wantNotice)
			}
		}
	}
}

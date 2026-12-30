package identity

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/stripe"
)

func TestCardPaceEndsBeforeTheLastHostingRenewal(t *testing.T) {
	for name, months := range map[string]int{"one renewal left": 1, "no more renewals": 0} {
		t.Run(name, func(t *testing.T) {
			b, recorder, clock, renewal, order := startedCardPaceFixture(t)
			payFixtureMonth(t, b, clock, order, renewal, 62500)
			submitPaceChange(t, b, paceInvoiceForm(t, b, endPaceID))
			customer := b.client
			form, _ := operatorEndForm(t, b, "notice-operator")
			last := renewal.AddDate(0, months, 0)
			if status, _, _ := b.request(http.MethodPost, orderEndPath, endForm(form, last), b.site.URL); status != http.StatusSeeOther {
				t.Fatalf("giving notice returned %d", status)
			}
			b.client = customer
			if months == 0 {
				syncCardPaceTwice(t, b)
				if len(recorder.calls) != 1 {
					t.Fatal("Stripe received a change after the last billed month")
				}
				return
			}

			recorder.err = errors.New("the provider reply was lost")
			if err := b.svc.SyncCardPace(t.Context()); err == nil || len(recorder.calls) != 2 {
				t.Error("the worker skipped the Pace end during the notice period")
			}
			*clock = last.Add(time.Hour)
			if !strings.Contains(mustPage(t, b, invoicePacePath+"?lang=en"), "Your Pace change is awaiting confirmation from Stripe.") {
				t.Error("the last billed month hid the missing confirmation")
			}
			if status := cardPaceInvoice(t, b, order, last, *clock, 12500); status != http.StatusInternalServerError {
				t.Fatalf("the renewal before confirmation returned %d", status)
			}
			recorder.err = nil
			syncCardPaceTwice(t, b)
			if len(recorder.calls) != 3 {
				t.Fatalf("Stripe received %d changes, want the start, end and one retry", len(recorder.calls))
			}
			got := recorder.calls[2]
			if !got.CancelAt.Equal(last.AddDate(0, 1, 0)) || !got.RenewAt.Equal(last) || len(got.Before) != 2 ||
				len(got.After) != 1 || got.After[0].AmountMinor != 12500 || got.Price != "" {
				t.Fatalf("the last renewal did not keep just hosting and its end date: %+v", got)
			}
			payFixtureMonth(t, b, clock, order, last, 12500)
		})
	}
}

func TestCardPaceEndInTheLastMinutes(t *testing.T) {
	for _, lead := range []time.Duration{6 * time.Minute, stripe.PaceRenewalLeadTime + time.Second, stripe.PaceRenewalLeadTime, time.Minute, time.Second} {
		t.Run(lead.String(), func(t *testing.T) {
			b, recorder, clock, start, order := startedCardPaceFixture(t)
			payFixtureMonth(t, b, clock, order, start, 62500)
			next := start.AddDate(0, 1, 0)
			missed := lead == stripe.PaceRenewalLeadTime+time.Second
			lastBill := lead == time.Second || missed
			if lastBill {
				giveHostingNotice(t, b, next)
			}
			*clock = next.Add(-lead)
			for lang, note := range map[string]string{"en": "you get that amount back", "da": "får du beløbet for Pace tilbage"} {
				expectText(t, mustPage(t, b, invoicePacePath+"?lang="+lang+"&pace="+endPaceID), note)
			}
			form := paceInvoiceForm(t, b, endPaceID)
			submitPaceChange(t, b, form)
			var end time.Time
			if err := b.pool.QueryRow(t.Context(), `SELECT effective_month FROM portal_pace_agreements WHERE order_id=$1 AND addon_id=$2`, order, endPaceID).Scan(&end); err != nil || !end.Equal(next) {
				t.Fatalf("the agreement charged an extra month of Pace: %v, %v", end, err)
			}
			// A worker can first see the end just as the safe window closes.
			if missed {
				*clock = next.Add(-stripe.PaceRenewalLeadTime)
			}
			syncCardPaceTwice(t, b)
			if next.Sub(*clock) > stripe.PaceRenewalLeadTime {
				if len(recorder.calls) != 2 || !recorder.calls[1].RenewAt.Equal(next) {
					t.Fatal("missed a renewal Stripe could still change")
				}
				payFixtureMonth(t, b, clock, order, next, 12500)
				return
			}
			if len(recorder.calls) != 1 {
				t.Fatal("attempted to change an invoice inside the Stripe safety window")
			}
			// The invoice is already on its way. Only its Pace line must go back.
			if lead == stripe.PaceRenewalLeadTime {
				// The worker can also run before the payment event arrives.
				*clock = next.Add(time.Minute)
				syncCardPaceTwice(t, b)
			}
			payFixtureMonth(t, b, clock, order, next, 62500)
			syncCardPaceTwice(t, b)
			if lastBill {
				if len(recorder.calls) != 1 || strings.Contains(receipt(t, b, "en"), "Your Pace change is awaiting confirmation from Stripe.") {
					t.Fatal("an end on the final bill has no later Stripe renewal to change")
				}
			} else if len(recorder.calls) != 2 || !recorder.calls[1].RenewAt.Equal(next.AddDate(0, 1, 0)) || len(recorder.calls[1].After) != 1 || recorder.calls[1].After[0].AmountMinor != 12500 {
				t.Fatal("Stripe did not keep just hosting for the following renewal")
			}
			// The refund check uses the database clock, not the simulated renewal.
			fixtureExec(t, migrationDB(t), `UPDATE portal_pace_agreements SET accepted_at=clock_timestamp()-interval '1 second' WHERE addon_id='pace-none'`)
			operatorFixturePage(t, b)
			mustTellOperator(t, b, map[string]string{"en": "Refund 500 DKK for Pace", "da": "Tilbagebetal 500 DKK for Pace"})
			period := next.Format("200601")
			recorder.server.mu.Lock()
			recorder.server.intents["pi_late"] = "in_plan_renewal_" + period
			recorder.server.mu.Unlock()
			charge := map[string]any{"id": "ch_late", "payment_intent": "pi_late", "amount_refunded": 50000}
			if status := sendEventAt(t, b, "/portal/stripe/webhook", "evt_late_refund", "charge.refunded", charge, webhookSecret, *clock); status != http.StatusOK {
				t.Fatal(status)
			}
			var reversed bool
			if err := b.pool.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM portal_charge_reversals WHERE order_id=$1)`, order).Scan(&reversed); err != nil || reversed || strings.Contains(operatorInbox(t, b, "en"), "Refund 500 DKK for Pace") {
				t.Fatal("refunding Pace must clear the notice and keep hosting funded")
			}
		})
	}
}

// Stripe bills the change it last received, which need not be the one the customer
// last accepted. An amount Stripe can't have billed never funds the month.
func TestCardPaceLateEndFundsTheBillStripeIssued(t *testing.T) {
	small := map[string]string{"en": "Refund 500 DKK for Pace", "da": "Tilbagebetal 500 DKK for Pace"}
	large := map[string]string{"en": "Refund 1,500 DKK for Pace", "da": "Tilbagebetal 1.500 DKK for Pace"}
	for name, tc := range map[string]struct {
		confirmed   bool // the portal knows that Stripe has the upgrade
		workerFirst bool // Stripe confirms the end before the payment event arrives
		bill        int64
		refund      map[string]string
	}{
		"upgrade never reached Stripe":            {bill: 62500, refund: small},
		"upgrade never reached Stripe, end first": {workerFirst: true, bill: 62500, refund: small},
		"reply to the upgrade was lost":           {workerFirst: true, bill: 162500, refund: large},
		"bill from before a confirmed upgrade":    {confirmed: true, workerFirst: true, bill: 62500},
	} {
		t.Run(name, func(t *testing.T) {
			b, recorder, clock, start, order := startedCardPaceFixture(t)
			payFixtureMonth(t, b, clock, order, start, 62500)
			next := start.AddDate(0, 1, 0)
			*clock = next.Add(-time.Hour)
			submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-medium"))
			if !tc.confirmed {
				recorder.err = errors.New("the provider did not confirm")
			}
			if err := b.svc.SyncCardPace(t.Context()); (err == nil) != tc.confirmed || len(recorder.calls) != 2 {
				t.Fatalf("the upgrade was not sent once: %v, %d calls", err, len(recorder.calls))
			}
			recorder.err = nil
			*clock = next.Add(-time.Minute)
			submitPaceChange(t, b, paceInvoiceForm(t, b, endPaceID))
			*clock = next.Add(time.Hour)
			if tc.workerFirst {
				syncCardPaceTwice(t, b)
			}
			status := cardPaceInvoice(t, b, order, next, *clock, tc.bill)
			if settled := chargeStates(t, b)[monthPeriod(next)] == "settled"; status != http.StatusOK || settled != (tc.refund != nil) {
				t.Fatalf("the bill returned %d and settled=%t", status, settled)
			}
			if tc.refund == nil {
				return
			}
			// The refund check uses the database clock, not the simulated renewal.
			fixtureExec(t, migrationDB(t), `UPDATE portal_pace_agreements SET accepted_at=clock_timestamp()-interval '1 second' WHERE addon_id='pace-none'`)
			operatorFixturePage(t, b)
			mustTellOperator(t, b, tc.refund)
		})
	}
}

// movePaceMonthsBack puts every simulated month in the past, because the refund check uses the
// database clock.
func movePaceMonthsBack(t *testing.T) {
	t.Helper()
	owner := migrationDB(t)
	fixtureExec(t, owner, `DELETE FROM portal_invoice_mails`)
	for _, move := range []string{
		"portal_pace_agreements SET accepted_at=accepted_at-interval '5 months',early_start_at=early_start_at-interval '5 months',effective_month=effective_month-interval '5 months'",
		"portal_pace_withdrawals SET withdrawn_at=withdrawn_at-interval '5 months'",
		"portal_order_charges SET (period,identity)=(SELECT p,'portal-'||order_id||'-'||p FROM to_char(to_date(period,'YYYY-MM')-interval '5 months','YYYY-MM') p) WHERE period<>'acceptance'",
	} {
		fixtureExec(t, owner, "UPDATE "+move)
	}
}

// Stripe can bill Pace again after a withdrawal, for example when the change never reached it.
func TestCardPaceWithdrawalRefundsLaterMonthsInFull(t *testing.T) {
	for name, refund := range map[string]string{"the only Pace": "Refund 500 DKK for Pace", "an upgrade": "Refund 1,000 DKK for Pace"} {
		t.Run(name, func(t *testing.T) {
			b, _, clock, month, order := startedCardPaceFixture(t)
			paid := int64(62500)
			payFixtureMonth(t, b, clock, order, month, paid)
			if name == "an upgrade" {
				submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-medium"))
				syncCardPaceTwice(t, b)
				month, paid = month.AddDate(0, 1, 0), 162500
				payFixtureMonth(t, b, clock, order, month, paid)
			}
			withdrawFixturePace(t, b)
			later := month.AddDate(0, 1, 0)
			payFixtureMonth(t, b, clock, order, later, paid)
			movePaceMonthsBack(t)
			b.signOut()
			configureOperatorBrowser(t, b)
			inbox := operatorInbox(t, b, "en")
			if strings.Count(inbox, refund) != 1 || !strings.Contains(inbox, "in_plan_renewal_"+later.Format("200601")) {
				t.Errorf("want one refund for the month after the withdrawal: %q", refund)
			}
		})
	}
}

// A withdrawn upgrade brings the earlier Pace back. When the customer withdraws from that one too in the
// month Stripe billed, they can owe for work done, so the operator gets no exact amount for it.
func TestAnEarlierPaceWithdrawnInTheBilledMonthHasNoExactRefund(t *testing.T) {
	b, _, clock, month, order := startedCardPaceFixture(t)
	payFixtureMonth(t, b, clock, order, month, 62500)
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-medium"))
	syncCardPaceTwice(t, b)
	*clock = clock.Add(time.Hour)
	withdrawFixturePace(t, b)
	billed := month.AddDate(0, 1, 0)
	payFixtureMonth(t, b, clock, order, billed, 162500)
	movePaceMonthsBack(t)
	b.signOut()
	configureOperatorBrowser(t, b)
	if !strings.Contains(operatorInbox(t, b, "en"), "Refund 1,000 DKK for Pace") {
		t.Error("want the difference to the earlier Pace")
	}
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_pace_withdrawals(id,change_id,withdrawn_at,issuer,subject,recipient,mail_subject,mail_body)
 SELECT $1,id,$2,'https://fixture.invalid','fixture-customer','customer@example.invalid','Fixture','Fixture' FROM portal_pace_agreements WHERE addon_id='pace-slow'`,
		secret(), billed.AddDate(0, -5, 3))
	if strings.Contains(operatorInbox(t, b, "en"), " DKK for Pace") {
		t.Error("the operator is told to refund Pace that the customer can owe for")
	}
	if !strings.Contains(operatorFixturePage(t, b), "Refund what was paid for Pace beyond the work done") {
		t.Error("the operator is not told about the withdrawal")
	}
}

// A customer can end Pace, order it again and withdraw. The customer can then owe for
// the month of the withdrawal, but not for a later one that Stripe still billed.
func TestCardPaceWithdrawalAfterAnEarlierEndRefundsOnlyLaterMonthsInFull(t *testing.T) {
	b, _, clock, start, order := startedCardPaceFixture(t)
	payFixtureMonth(t, b, clock, order, start, 62500)
	submitPaceChange(t, b, paceInvoiceForm(t, b, endPaceID))
	syncCardPaceTwice(t, b)
	payFixtureMonth(t, b, clock, order, start.AddDate(0, 1, 0), 12500)
	again := start.AddDate(0, 2, 0)
	*clock = again.AddDate(0, 0, -10)
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-slow"))
	syncCardPaceTwice(t, b)
	payFixtureMonth(t, b, clock, order, again, 62500)
	withdrawFixturePace(t, b)
	later := again.AddDate(0, 1, 0)
	payFixtureMonth(t, b, clock, order, later, 62500)
	movePaceMonthsBack(t)
	if !strings.Contains(operatorFixturePage(t, b), "Refund what was paid for Pace beyond the work done") {
		t.Error("the operator is not told about the withdrawal")
	}
	inbox := operatorInbox(t, b, "en")
	if strings.Count(inbox, "Refund 500 DKK for Pace") != 1 || !strings.Contains(inbox, "in_plan_renewal_"+later.Format("200601")) {
		t.Error("want one full refund, for the month after the withdrawal")
	}
}

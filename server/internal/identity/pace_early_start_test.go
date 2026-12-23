package identity

// cspell:words bestille færdigt

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func withdrawFixturePace(t *testing.T, b *browserFixture) {
	t.Helper()
	form := workNativeForm(t, mustPage(t, b, invoicePacePath+"?lang=en"), "requests/"+proposalRequestID+"/pace-change/withdrawal")
	if status, _, _ := b.request(http.MethodPost, invoicePacePath+"/pace-change/withdrawal", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the Pace withdrawal returned %d", status)
	}
}

func TestPaceWaitsUntilTheProjectIsComplete(t *testing.T) {
	b, _ := invoicePaceFixture(t)
	fields := paceInvoiceForm(t, b, "pace-medium")
	fixtureExec(t, migrationDB(t), `DELETE FROM portal_order_completions`)
	for lang, note := range map[string]string{
		"en": "You can order Pace once the project is marked complete.",
		"da": "Du kan bestille Pace, når projektet er markeret som færdigt.",
	} {
		page := mustPage(t, b, invoicePacePath+"?lang="+lang+"&pace=pace-medium")
		if !strings.Contains(page, note) || strings.Contains(page, `value="pace-medium"`) {
			t.Errorf("%s: an unfinished project must explain when Pace can be ordered and offer none", lang)
		}
	}
	if status, _, _ := b.request(http.MethodPost, invoicePacePath+"/pace-change", fields, b.site.URL); status != http.StatusConflict {
		t.Fatalf("Pace for an unfinished project returned %d", status)
	}
	// The running Pace can always be ended.
	submitPaceChange(t, b, paceInvoiceForm(t, b, endPaceID))
}

func TestPaceStartsOnTheFirstOfTheNextMonth(t *testing.T) {
	b, current := invoicePaceFixture(t)
	fields := paceInvoiceForm(t, b, "pace-medium")
	if fields.Get("early_start") != "yes" {
		t.Fatal("the Pace order does not require the customer's request to start")
	}
	refused := url.Values{}
	copyForm(refused, fields)
	refused.Del("early_start")
	if status, _, _ := b.request(http.MethodPost, invoicePacePath+"/pace-change", refused, b.site.URL); status != http.StatusConflict {
		t.Fatalf("a Pace order without the request to start returned %d", status)
	}
	submitPaceChange(t, b, fields)
	order, next := fields.Get("order"), current.AddDate(0, 1, 0)
	var agreements int
	var month string
	var requested bool
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*),min(to_char(effective_month,'YYYY-MM')),bool_and(early_start_at=accepted_at)
 FROM portal_pace_agreements WHERE order_id=$1`, order).Scan(&agreements, &month, &requested); err != nil || agreements != 1 || month != monthPeriod(next) || !requested {
		t.Fatalf("agreements=%d start=%s early start recorded=%t: %v", agreements, month, requested, err)
	}
	// The customer never confirmed the email. The agreed month still bills it.
	if err := b.svc.recordDueCharges(t.Context(), next.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var gross int64
	if err := b.pool.QueryRow(t.Context(), `SELECT gross_minor FROM portal_order_charges WHERE order_id=$1 AND period=$2`,
		order, monthPeriod(next)).Scan(&gross); err != nil || gross != 167400 {
		t.Fatalf("the first month charged %d, want 167400: %v", gross, err)
	}
}

func TestPaceStartedOnAnInvoiceCanBeWithdrawn(t *testing.T) {
	b, current := invoicePaceFixture(t)
	fields := paceInvoiceForm(t, b, "pace-medium")
	submitPaceChange(t, b, fields)
	fixtureExec(t, migrationDB(t), `UPDATE portal_pace_agreements SET effective_month=$1`, current)
	page := mustPage(t, b, invoicePacePath+"?lang=en")
	if !strings.Contains(page, "Medium Pace started in "+current.Format("January 2006")) || !strings.Contains(page, "you pay for the work done before then") {
		t.Fatal("running Pace does not explain its start and what a withdrawal costs")
	}
	withdrawFixturePace(t, b)
	var body string
	if err := b.pool.QueryRow(t.Context(), `SELECT mail_body FROM portal_pace_withdrawals`).Scan(&body); err != nil || !strings.Contains(body, "You pay for the Pace work done before you withdrew.") || !strings.Contains(body, "We received your withdrawal from ") || !strings.Contains(body, " (UTC).") {
		t.Fatalf("the withdrawal receipt omits the payment for work done: %v", err)
	}
	b.signOut()
	configureOperatorBrowser(t, b)
	if page := mustPage(t, b, "/portal/operator/requests/"+proposalRequestID+"?lang=en"); !strings.Contains(page, "Refund what was paid for Pace beyond the work done, within 14 days") {
		t.Fatal("the operator is not told to refund the rest")
	}
}

func TestPaceWithdrawnBeforeItsStartOwesNoRefund(t *testing.T) {
	b, _ := invoicePaceFixture(t)
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-medium"))
	withdrawFixturePace(t, b)
	b.signOut()
	configureOperatorBrowser(t, b)
	if page := mustPage(t, b, "/portal/operator/requests/"+proposalRequestID+"?lang=en"); strings.Contains(page, "Refund what was paid for Pace") {
		t.Fatal("the operator is asked to refund Pace that never started")
	}
}

func TestCardPaceWithdrawalIsUndoneAtStripe(t *testing.T) {
	b, recorder, clock, renewal := openCardPaceFixture(t)
	order := orderID(t, b)
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-slow"))
	if err := b.svc.SyncCardPace(t.Context()); err != nil || len(recorder.calls) != 1 || !recorder.calls[0].RenewAt.Equal(renewal) {
		t.Fatalf("the agreed start did not reach Stripe without a receipt: %v, %d calls", err, len(recorder.calls))
	}
	*clock = renewal.Add(time.Hour)
	if status := cardPaceInvoice(t, b, order, renewal, *clock, 62500); status != http.StatusOK {
		t.Fatalf("the first Pace month returned %d", status)
	}
	withdrawFixturePace(t, b)
	*clock = clock.Add(time.Hour)
	for range 2 {
		if err := b.svc.SyncCardPace(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if len(recorder.calls) != 2 {
		t.Fatalf("Stripe received %d changes, want the start and its removal once", len(recorder.calls))
	}
	got := recorder.calls[1]
	next := renewal.AddDate(0, 1, 0)
	if got.Agreement == recorder.calls[0].Agreement || got.Price != "" || !got.RenewAt.Equal(next) ||
		len(got.Before) != 2 || len(got.After) != 1 || got.After[0].AmountMinor != 12500 {
		t.Fatalf("the withdrawn Pace was not removed from the next renewal: %+v", got)
	}
	*clock = next.Add(time.Hour)
	if status := cardPaceInvoice(t, b, order, next, *clock, 12500); status != http.StatusOK || chargeStates(t, b)[monthPeriod(next)] != "settled" {
		t.Fatalf("the renewal without Pace was not recorded: %d", status)
	}
}

func TestCardPaceWithdrawnTooLateForTheRenewalRecordsThePaidMonth(t *testing.T) {
	b, recorder, clock, renewal := openCardPaceFixture(t)
	order := orderID(t, b)
	*clock = renewal.AddDate(0, 0, -10)
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-slow"))
	if err := b.svc.SyncCardPace(t.Context()); err != nil || len(recorder.calls) != 1 {
		t.Fatalf("the agreed start did not reach Stripe: %v", err)
	}
	*clock = renewal.Add(-time.Minute)
	withdrawFixturePace(t, b)
	*clock = renewal.Add(time.Hour)
	if status := cardPaceInvoice(t, b, order, renewal, *clock, 62500); status != http.StatusOK || chargeStates(t, b)[monthPeriod(renewal)] != "settled" {
		t.Fatalf("the paid month was not recorded after a late withdrawal: %d", status)
	}
	b.signOut()
	configureOperatorBrowser(t, b)
	if page := mustPage(t, b, "/portal/operator/requests/"+proposalRequestID+"?lang=en"); !strings.Contains(page, "Refund what was paid for Pace beyond the work done") {
		t.Fatal("the operator is not told to refund the month charged after the withdrawal")
	}
}

func TestPaceUpgradeWithdrawnKeepsThePaidEarlierPace(t *testing.T) {
	b, request, order := paidPaceFixture(t)
	owner := migrationDB(t)
	change := secret()
	fixtureExec(t, owner, `INSERT INTO portal_pace_agreements (id,order_id,addon_id,addon_minor,monthly_minor,effective_month,
 accepted_at,early_start_at,issuer,subject,lang,review_sha256,terms_sha256,recipient,mail_subject,mail_body,notice_required)
 VALUES ($1,$2,'pace-medium',150000,159900,'2026-03-01','2026-02-25T12:00:00Z','2026-02-25T12:00:00Z',
 'https://fixture.invalid','fixture-customer','en',repeat('a',64),repeat('b',64),'customer@example.invalid','Fixture','Fixture',true)`, change, order)
	withdrawn := time.Date(2026, 3, 5, 12, 0, 0, 0, time.UTC)
	seedPaceSettlement(t, b, order, "2026-03", withdrawn.AddDate(0, 0, -3), 159_900)
	assertPaceFunding(t, b, request, "private-client-key", withdrawn.Add(-time.Hour), "medium", "2026-03")
	fixtureExec(t, owner, `INSERT INTO portal_pace_withdrawals(id,change_id,withdrawn_at,issuer,subject,recipient,mail_subject,mail_body)
 VALUES($1,$2,$3,'https://fixture.invalid','fixture-customer','customer@example.invalid','Fixture','Fixture')`, secret(), change, withdrawn)
	assertPaceFunding(t, b, request, "private-client-key", withdrawn.Add(time.Hour), "slow", "2026-03")
}

// Stripe can have applied a change whose reply was lost. Withdrawing from it
// must still remove it, and either bill Stripe then sends is recorded.
func TestCardPaceWithdrawnAfterALostReplyIsStillRemoved(t *testing.T) {
	for name, paid := range map[string]int64{"Stripe had the change": 62500, "Stripe never got the change": 12500} {
		t.Run(name, func(t *testing.T) {
			b, recorder, clock, renewal := openCardPaceFixture(t)
			order := orderID(t, b)
			*clock = renewal.AddDate(0, 0, -10)
			submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-slow"))
			recorder.err = errors.New("the provider reply was lost")
			if err := b.svc.SyncCardPace(t.Context()); err == nil || len(recorder.calls) != 1 {
				t.Fatalf("the lost reply was not reported: %v", err)
			}
			*clock = renewal.Add(-time.Minute)
			withdrawFixturePace(t, b)
			*clock = renewal.Add(time.Hour)
			if status := cardPaceInvoice(t, b, order, renewal, *clock, paid); status != http.StatusOK || chargeStates(t, b)[monthPeriod(renewal)] != "settled" {
				t.Fatalf("the month Stripe charged was not recorded: %d", status)
			}
			recorder.err = nil
			for range 2 {
				if err := b.svc.SyncCardPace(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			if len(recorder.calls) != 2 {
				t.Fatalf("Stripe received %d changes, want the lost start and one removal", len(recorder.calls))
			}
			got := recorder.calls[1]
			if !got.Undo || got.Price != "" || !got.RenewAt.Equal(renewal.AddDate(0, 1, 0)) || len(got.Before) != 2 || len(got.After) != 1 {
				t.Fatalf("the withdrawn Pace was not removed: %+v", got)
			}
		})
	}
}

func TestCardPaceWithdrawalIsUndoneBeforeALaterOrderEnd(t *testing.T) {
	for name, months := range map[string]int{"still bills": 3, "ends first": 0} {
		t.Run(name, func(t *testing.T) {
			b, recorder, clock, renewal := openCardPaceFixture(t)
			order := orderID(t, b)
			submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-slow"))
			if err := b.svc.SyncCardPace(t.Context()); err != nil {
				t.Fatal(err)
			}
			*clock = renewal.Add(time.Hour)
			last := renewal.AddDate(0, months, 0)
			cancelAt := last.AddDate(0, 1, 0)
			owner := migrationDB(t)
			fixtureExec(t, owner, `INSERT INTO portal_order_ends(order_id,last_month,source,operator_issuer,operator_subject)
 VALUES($1,$2,'operator','https://fixture.invalid','ending-operator')`, order, last)
			fixtureExec(t, owner, `INSERT INTO portal_card_cancellations(order_id,subscription_id,cancel_at) VALUES($1,'sub_pace_fixture',$2)`, order, cancelAt)
			withdrawFixturePace(t, b)
			if err := b.svc.SyncCardPace(t.Context()); err != nil {
				t.Fatal(err)
			}
			if months == 0 {
				if len(recorder.calls) != 1 {
					t.Fatal("a subscription that is ending was changed")
				}
				return
			}
			if len(recorder.calls) != 2 || !recorder.calls[1].CancelAt.Equal(cancelAt) || len(recorder.calls[1].After) != 1 {
				t.Fatalf("the withdrawn Pace is still billed until the order ends: %+v", recorder.calls)
			}
		})
	}
}

// A receipt that an earlier release stored cannot move an agreed early start.
func TestPaceEarlyStartIgnoresALaterReceiptMonth(t *testing.T) {
	b, current := invoicePaceFixture(t)
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-medium"))
	next := current.AddDate(0, 1, 0)
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_pace_notice_receipts(change_id,acknowledged_at,withdrawal_ends_at,effective_month)
 SELECT id,accepted_at,accepted_at+interval '15 days',$1 FROM portal_pace_agreements`, next.AddDate(0, 1, 0))
	if gross := monthCharge(t, b, next); gross != 167400 {
		t.Fatalf("the agreed first month charged %d", gross)
	}
}

func TestRefundingWithdrawnPaceKeepsTheRestOfTheMonth(t *testing.T) {
	for name, c := range map[string]struct {
		refund    int64
		reversals int
	}{"only Pace": {50000, 0}, "the whole month": {62500, 1}} {
		t.Run(name, func(t *testing.T) {
			b, recorder, clock, renewal := openCardPaceFixture(t)
			order := orderID(t, b)
			submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-slow"))
			if err := b.svc.SyncCardPace(t.Context()); err != nil {
				t.Fatal(err)
			}
			*clock = renewal.Add(time.Hour)
			if status := cardPaceInvoice(t, b, order, renewal, *clock, 62500); status != http.StatusOK {
				t.Fatalf("the first Pace month returned %d", status)
			}
			withdrawFixturePace(t, b)
			// Make the withdrawal effective on the database clock too.
			fixtureExec(t, migrationDB(t), `UPDATE portal_pace_withdrawals SET withdrawn_at=clock_timestamp()-interval '1 second'
 WHERE withdrawn_at>clock_timestamp()`)
			fake := recorder.server
			fake.mu.Lock()
			fake.intents["pi_pace"] = "in_plan_renewal_" + renewal.Format("200601")
			fake.mu.Unlock()
			if status := sendEventAt(t, b, "/portal/stripe/webhook", "evt_pace_refund", "charge.refunded",
				map[string]any{"id": "ch_pace", "payment_intent": "pi_pace", "amount_refunded": c.refund}, webhookSecret, *clock); status != http.StatusOK {
				t.Fatalf("the refund returned %d", status)
			}
			var reversals int
			if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_charge_reversals`).Scan(&reversals); err != nil || reversals != c.reversals {
				t.Fatalf("a refund of %d recorded %d reversed months: %v", c.refund, reversals, err)
			}
		})
	}
}

func TestSettlementLimitCountsOnlyChargesStillPaid(t *testing.T) {
	o := projectOrder{OneTimeMinor: 100_000, MonthlyMinor: 10_000, Charges: []orderCharge{
		{GrossMinor: 100_000}, {GrossMinor: 160_000}, {GrossMinor: 160_000, Reversal: "refunded"},
	}}
	if got := o.settlementLimitMinor(); got != 260_000 {
		t.Fatalf("limit = %d, want the charges that were not refunded", got)
	}
	o.Charges = nil
	if got := o.settlementLimitMinor(); got != 110_000 {
		t.Fatalf("limit = %d, want the price of the order", got)
	}
}

// A removal that missed its renewal must be tried until Stripe has the earlier
// bill, and the month Stripe charged in between still funds the order.
func TestMissedCardPaceRemovalIsRetriedAtTheNextRenewal(t *testing.T) {
	b, recorder, clock, renewal := openCardPaceFixture(t)
	order := orderID(t, b)
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-slow"))
	if err := b.svc.SyncCardPace(t.Context()); err != nil {
		t.Fatal(err)
	}
	*clock = renewal.Add(time.Hour)
	if status := cardPaceInvoice(t, b, order, renewal, *clock, 62500); status != http.StatusOK {
		t.Fatalf("the first Pace month returned %d", status)
	}
	withdrawFixturePace(t, b)
	recorder.err = errors.New("the card payment is overdue")
	if err := b.svc.SyncCardPace(t.Context()); err == nil {
		t.Fatal("a failed removal was not reported")
	}
	page := mustPage(t, b, invoicePacePath+"?lang=en&pace=pace-slow")
	if !strings.Contains(page, "awaiting confirmation from Stripe") || strings.Contains(page, `name="pace_review"`) {
		t.Fatal("Pace can be ordered again before Stripe dropped the withdrawn one")
	}
	missed := renewal.AddDate(0, 1, 0)
	*clock = missed.Add(time.Hour)
	if status := cardPaceInvoice(t, b, order, missed, *clock, 62500); status != http.StatusOK || chargeStates(t, b)[monthPeriod(missed)] != "settled" {
		t.Fatalf("the month Stripe charged with Pace was not recorded: %d", status)
	}
	recorder.err = nil
	calls := len(recorder.calls)
	for range 2 {
		if err := b.svc.SyncCardPace(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if len(recorder.calls) != calls+1 || !recorder.calls[calls].RenewAt.Equal(missed.AddDate(0, 1, 0)) || len(recorder.calls[calls].After) != 1 {
		t.Fatalf("the missed removal was not sent for the next renewal: %+v", recorder.calls)
	}
	last := missed.AddDate(0, 1, 0)
	*clock = last.Add(time.Hour)
	if status := cardPaceInvoice(t, b, order, last, *clock, 12500); status != http.StatusOK || chargeStates(t, b)[monthPeriod(last)] != "settled" {
		t.Fatalf("the month without Pace was not recorded: %d", status)
	}
}

func TestOperatorRefundsPaceChargedAfterAWithdrawalBeforeItsStart(t *testing.T) {
	b, recorder, clock, renewal := openCardPaceFixture(t)
	order := orderID(t, b)
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-slow"))
	if err := b.svc.SyncCardPace(t.Context()); err != nil {
		t.Fatal(err)
	}
	*clock = clock.Add(time.Hour)
	withdrawFixturePace(t, b)
	recorder.err = errors.New("Stripe is unavailable")
	if err := b.svc.SyncCardPace(t.Context()); err == nil {
		t.Fatal("a failed removal was not reported")
	}
	*clock = renewal.Add(time.Hour)
	if status := cardPaceInvoice(t, b, order, renewal, *clock, 62500); status != http.StatusOK {
		t.Fatalf("the charged month returned %d", status)
	}
	recorder.err = nil
	if err := b.svc.SyncCardPace(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.signOut()
	configureOperatorBrowser(t, b)
	if page := mustPage(t, b, "/portal/operator/requests/"+proposalRequestID+"?lang=en"); !strings.Contains(page, "Refund what was paid for Pace beyond the work done") {
		t.Fatal("the operator is not told to refund Pace charged after the withdrawal")
	}
}

package identity

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/stripe"
)

type cardPaceRecorder struct {
	StripeAPI
	calls      []stripe.PaceChange
	err        error
	afterPrice func()
	server     *fakeStripe
	applied    string
}

func (s *cardPaceRecorder) ResolvePacePrice(_ context.Context, name, tier string, amount int64) (string, error) {
	if name == "Medium Pace" && tier == "pace-medium" && amount == 150_000 {
		return "price_medium", nil
	}
	if name != "Slow Pace" || tier != "pace-slow" || amount != 50_000 {
		return "", errors.New("unexpected fixture price")
	}
	if s.afterPrice != nil {
		s.afterPrice()
	}
	return "price_slow", nil
}

func (s *cardPaceRecorder) ApplyPaceChange(_ context.Context, change stripe.PaceChange, _ func() time.Time) error {
	s.calls = append(s.calls, change)
	return s.err
}

func (s *cardPaceRecorder) AppliedPaceChange(_ context.Context, subscription, _ string) (string, error) {
	if subscription != "sub_pace_fixture" {
		return "", errors.New("unexpected fixture subscription")
	}
	return s.applied, nil
}

func openCardPaceFixture(t *testing.T) (*browserFixture, *cardPaceRecorder, *time.Time, time.Time) {
	t.Helper()
	b, server := cardOrderFixture(t, 0, 12500)
	placeCardOrder(t, b)
	order := orderID(t, b)
	if status := sendEvent(t, b, "evt_plan_checkout", "checkout.session.completed",
		map[string]any{"id": "cs_test_1", "mode": "subscription", "payment_status": "no_payment_required", "subscription": "sub_pace_fixture"},
		webhookSecret); status != 200 {
		t.Fatalf("the subscription completion returned %d", status)
	}
	sessions := server.sessions()
	if len(sessions) != 1 {
		t.Fatalf("expected one subscription checkout, got %d sessions", len(sessions))
	}
	anchor, err := strconv.ParseInt(sessions[0].Get("subscription_data[billing_cycle_anchor]"), 10, 64)
	if err != nil || anchor <= 0 {
		t.Fatal("the subscription checkout did not capture a billing anchor")
	}
	renewal := time.Unix(anchor, 0).UTC()
	month := renewal.AddDate(0, -1, 0)
	accepted := renewal.AddDate(0, 0, -19)
	fixtureExec(t, migrationDB(t), `UPDATE portal_orders SET monthly_from=$1 WHERE id=$2`, month, order)

	tierClock := accepted
	cfg := *b.svc.cardBilling()
	recorder := &cardPaceRecorder{StripeAPI: cfg.Stripe, server: server}
	cfg.Stripe, cfg.Now = recorder, func() time.Time { return tierClock }
	if err := b.svc.EnableCardBilling(cfg); err != nil {
		t.Fatal(err)
	}
	setPacePurchaseFixture(t, b, true, true)
	completeFixtureOrder(t)
	if err := b.svc.LinkOrderTerms(checkoutFixtureTerms(fixtureTermsEN, fixtureTermsDA, true)); err != nil {
		t.Fatal(err)
	}
	return b, recorder, &tierClock, renewal
}

func TestCardPaceEndDuringHostingNotice(t *testing.T) {
	b, recorder, clock, renewal, order := startedCardPaceFixture(t)
	payFixtureMonth(t, b, clock, order, renewal, 62500)
	upgrade := paceInvoiceForm(t, b, "pace-medium")
	last := renewal.AddDate(0, 1, 0)
	giveHostingNotice(t, b, last)
	for _, lang := range []string{"en", "da"} {
		page := receipt(t, b, lang)
		if !strings.Contains(page, "pace=pace-none#pace-review") || strings.Contains(page, `id="pace-plan"`) {
			t.Fatalf("%s: only ending Pace should be available during notice", lang)
		}
	}
	if status, _, _ := b.request("POST", invoicePacePath+"/pace-change", upgrade, b.site.URL); status != 409 {
		t.Fatal("an old upgrade form should conflict with the hosting notice", status)
	}
	end := paceInvoiceForm(t, b, endPaceID)
	review := mustPage(t, b, invoicePacePath+"?lang=en&pace="+endPaceID)
	for range 2 {
		submitPaceChange(t, b, end)
	}
	var body string
	if err := b.pool.QueryRow(t.Context(), `SELECT p.mail_body FROM portal_pace_agreements p JOIN portal_orders o ON o.id=p.order_id
 WHERE p.order_id=$1 AND p.addon_id=$2 AND (p.issuer,p.subject)=(o.client_issuer,o.client_subject)`, order, endPaceID).Scan(&body); err != nil {
		t.Fatal("missing Pace end or customer identity", err)
	}
	statement, _, _ := strings.Cut(body, "\n\n")
	if !strings.Contains(statement, last.Format("January 2006")) || !strings.Contains(statement, "125 DKK") || !strings.Contains(review, statement) {
		t.Fatal("the recorded Pace end differs from the customer's review")
	}
	syncCardPaceTwice(t, b)
	if len(recorder.calls) != 2 {
		t.Fatalf("Stripe received %d changes, want one start and one end", len(recorder.calls))
	}
	job := recorder.calls[1]
	if !job.RenewAt.Equal(last) || !job.CancelAt.Equal(last.AddDate(0, 1, 0)) || len(job.After) != 1 || job.After[0].AmountMinor != 12500 {
		t.Fatalf("ending Pace changed the hosting schedule: %+v", job)
	}
	payFixtureMonth(t, b, clock, order, last, 12500)
	if page := receipt(t, b, "en"); strings.Contains(page, "pace=pace-none#pace-review") || strings.Contains(page, ">End monthly billing</button>") || strings.Contains(page, "end=hosting") {
		t.Fatal("the last month still offers a later end")
	}
}

func TestCardPacePurchaseRechecksRolloutBeforeCommit(t *testing.T) {
	b, recorder, _, _ := openCardPaceFixture(t)
	fields := paceInvoiceForm(t, b, "pace-slow")
	recorder.afterPrice = func() {
		setPacePurchaseFixture(t, b, true, false)
	}
	if status, _, _ := b.request("POST", invoicePacePath+"/pace-change", fields, b.site.URL); status != 403 {
		t.Fatalf("the purchase replied %d after the rollout setting changed", status)
	}
	var agreements, intents int
	if err := b.pool.QueryRow(t.Context(), `SELECT
 (SELECT count(*) FROM portal_pace_agreements WHERE order_id=$1),
 (SELECT count(*) FROM portal_card_pace_intents WHERE order_id=$1)`,
		fields.Get("order")).Scan(&agreements, &intents); err != nil || agreements != 0 || intents != 0 {
		t.Fatalf("closed activation left %d agreements and %d card intents: %v", agreements, intents, err)
	}
}

func TestCardPaceWorkerRecordsOnlyAConfirmedRenewalChange(t *testing.T) {
	b, recorder, tierClock, renewal := openCardPaceFixture(t)
	order := orderID(t, b)
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-slow"))
	awaitReceiptFixture(t, order)
	acknowledgeFixturePace(t, b, order)
	var change string
	if err := b.pool.QueryRow(t.Context(), `SELECT change_id FROM portal_card_pace_intents WHERE order_id=$1`, order).Scan(&change); err != nil {
		t.Fatal("the card agreement did not record its Stripe intent", err)
	}
	*tierClock = withdrawalDeadline(*tierClock).Add(-time.Second)
	if err := b.svc.SyncCardPace(t.Context()); err != nil || len(recorder.calls) != 0 {
		t.Fatalf("the card adapter was reached before withdrawal closed: %v", err)
	}

	*tierClock = renewal.Add(-time.Hour)
	recorder.err = errors.New("the provider reply was lost")
	if err := b.svc.SyncCardPace(t.Context()); err == nil || len(recorder.calls) != 1 {
		t.Fatalf("an uncertain provider result was not left for retry: %v", err)
	}
	assertCardPaceApplication(t, b, change, false)
	*tierClock = renewal.Add(time.Hour)
	page := mustPage(t, b, invoicePacePath+"?lang=en")
	if !strings.Contains(page, "Your Pace change is awaiting confirmation from Stripe.") {
		t.Fatal("the customer could not see that Stripe confirmation was pending")
	}
	if status := cardPaceInvoice(t, b, order, renewal, *tierClock, 62500); status != 500 || len(chargeStates(t, b)) != 0 {
		t.Fatalf("an unconfirmed Pace change granted funding: %d", status)
	}
	recorder.err = nil
	if err := b.svc.SyncCardPace(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertCardPaceApplication(t, b, change, true)
	if err := b.svc.SyncCardPace(t.Context()); err != nil || len(recorder.calls) != 2 {
		t.Fatalf("the verified agreement was sent to Stripe a second time: %v, %d calls", err, len(recorder.calls))
	}
	got := recorder.calls[1]
	if got.Agreement != change || got.Order != order || got.Subscription != "sub_pace_fixture" || got.Price != "price_slow" ||
		!got.RenewAt.Equal(renewal) || len(got.Before) != 1 || got.Before[0].AmountMinor != 12500 ||
		len(got.After) != 2 || got.After[0].AmountMinor+got.After[1].AmountMinor != 62500 {
		t.Fatalf("the adapter did not receive the accepted change: %+v", got)
	}
	if status := cardPaceInvoice(t, b, order, renewal, *tierClock, 62500); status != 200 ||
		chargeStates(t, b)[monthPeriod(renewal)] != "settled" {
		t.Fatalf("the retried invoice did not fund the confirmed renewal: %d", status)
	}
}

func TestCardPaceWithdrawalPreventsTheProviderChange(t *testing.T) {
	b, recorder, tierClock, _ := openCardPaceFixture(t)
	*tierClock = time.Now()
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-slow"))
	page := mustPage(t, b, invoicePacePath+"?lang=en")
	form := workNativeForm(t, page, "requests/"+proposalRequestID+"/pace-change/withdrawal")
	if status, _, _ := b.request("POST", invoicePacePath+"/pace-change/withdrawal", form, b.site.URL); status != 303 {
		t.Fatalf("the card Pace withdrawal returned %d", status)
	}
	var start time.Time
	if err := b.pool.QueryRow(t.Context(), `SELECT p.effective_month FROM portal_pace_agreements p JOIN portal_pace_withdrawals w ON w.change_id=p.id
 WHERE w.change_id=$1`, form.Get("change")).Scan(&start); err != nil {
		t.Fatal("the card Pace withdrawal was not saved", err)
	}
	*tierClock = start.Add(-time.Hour)
	// The worker only makes sure that Stripe does not have the change.
	syncCardPaceTwice(t, b)
	if len(recorder.calls) != 1 || !recorder.calls[0].Undo || recorder.calls[0].Price != "" || len(recorder.calls[0].After) != 1 {
		t.Fatalf("a withdrawn agreement reached Stripe: %+v", recorder.calls)
	}
}

func TestCardPaceEndingSupersedesAnUpgradeScheduledForALaterMonth(t *testing.T) {
	b, recorder, clock, renewal := openCardPaceFixture(t)
	*clock = renewal.Add(-48 * time.Hour)
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-slow"))
	acknowledgeFixturePace(t, b, orderID(t, b))
	*clock = clock.Add(time.Second)
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-none"))
	var ending string
	if err := b.pool.QueryRow(t.Context(), `SELECT id FROM portal_pace_agreements WHERE addon_id=$1 AND effective_month=$2`,
		endPaceID, renewal).Scan(&ending); err != nil {
		t.Fatal("the next renewal was not preserved when ending Pace", err)
	}
	if err := b.svc.SyncCardPace(t.Context()); err != nil || len(recorder.calls) != 1 {
		t.Fatalf("the hosting-only bill was not verified: %v, %d calls", err, len(recorder.calls))
	}
	got := recorder.calls[0]
	if got.Agreement != ending || got.Price != "" || len(got.Before) != 1 || len(got.After) != 1 || got.Before[0] != got.After[0] {
		t.Fatalf("ending the future plan changed the hosting-only bill: %+v", got)
	}
	assertCardPaceApplication(t, b, ending, true)
	*clock = renewal.AddDate(0, 1, 0).Add(time.Hour)
	if err := b.svc.SyncCardPace(t.Context()); err != nil || len(recorder.calls) != 1 {
		t.Fatalf("the superseded upgrade reached Stripe: %v, %d calls", err, len(recorder.calls))
	}
}

// Stripe can apply a change although the portal never got the reply. Ending Pace
// before the retry must still remove it from later bills.
func TestCardPaceEndAfterALostReply(t *testing.T) {
	for name, lastBill := range map[string]bool{"hosting goes on": false, "last bill": true} {
		t.Run(name, func(t *testing.T) {
			b, recorder, clock, renewal := openCardPaceFixture(t)
			order := orderID(t, b)
			submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-slow"))
			recorder.err = errors.New("the provider reply was lost")
			if err := b.svc.SyncCardPace(t.Context()); err == nil || len(recorder.calls) != 1 {
				t.Fatal("expected one change without a reply", err)
			}
			started := recorder.calls[0].Agreement
			recorder.applied, recorder.err = started, nil
			assertCardPaceApplication(t, b, started, false)
			if lastBill {
				giveHostingNotice(t, b, renewal)
			}
			*clock = renewal.Add(-time.Minute)
			submitPaceChange(t, b, paceInvoiceForm(t, b, endPaceID))
			syncCardPaceTwice(t, b)
			assertCardPaceApplication(t, b, started, true)
			payFixtureMonth(t, b, clock, order, renewal, 62500)
			syncCardPaceTwice(t, b)
			if len(recorder.calls) != 2 {
				t.Fatalf("Stripe received %d changes, want 2", len(recorder.calls))
			}
			last := recorder.calls[1]
			if lastBill {
				// No later renewal needs the end, so the first change confirms itself.
				if last.Agreement != started {
					t.Fatalf("changed the subscription after its last bill: %+v", last)
				}
				return
			}
			if !last.Undo || !last.RenewAt.Equal(renewal.AddDate(0, 1, 0)) || len(last.Before) != 2 ||
				last.Before[0].AmountMinor+last.Before[1].AmountMinor != 62500 || len(last.After) != 1 || last.After[0].AmountMinor != 12500 {
				t.Fatalf("the end does not start from the bill Stripe has: %+v", last)
			}
		})
	}
}

func cardPaceInvoice(t *testing.T, b *browserFixture, order string, month, at time.Time, amount int64) int {
	t.Helper()
	period := month.Format("200601")
	return sendEventAt(t, b, "/portal/stripe/webhook", "evt_plan_renewal_"+period, "invoice.paid", map[string]any{
		"id": "in_plan_renewal_" + period, "billing_reason": "subscription_cycle", "amount_paid": amount,
		"currency": "dkk", "created": month.Unix(), "parent": map[string]any{"subscription_details": map[string]any{
			"subscription": "sub_pace_fixture", "metadata": map[string]string{"portal_order": order}}},
	}, webhookSecret, at)
}

func assertCardPaceApplication(t *testing.T, b *browserFixture, change string, expected bool) {
	t.Helper()
	var stored bool
	if err := b.pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM portal_card_pace_applications WHERE change_id=$1)`,
		change).Scan(&stored); err != nil || stored != expected {
		t.Fatalf("provider application stored=%t, want %t: %v", stored, expected, err)
	}
}

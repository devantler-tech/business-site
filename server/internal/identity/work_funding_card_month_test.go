package identity

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestWorkFundingUsesFirstRecordedCardMonth(t *testing.T) {
	b, _ := cardOrderFixture(t, 0, 12500)
	placeCardOrder(t, b)
	ctx := t.Context()
	order := orderID(t, b)
	var agreedMonth time.Time
	if err := b.pool.QueryRow(ctx, `SELECT monthly_from FROM portal_orders WHERE id=$1`, order).Scan(&agreedMonth); err != nil {
		t.Fatal(err)
	}
	agreed := monthPeriod(agreedMonth)
	if confirmation := checkoutConfirmationBody(t, b); !strings.Contains(confirmation, "starting no earlier than "+agreed) {
		t.Fatal("confirmation did not name the earliest billing month")
	}
	if status := sendEvent(t, b, "evt_month_setup", "checkout.session.completed", map[string]any{
		"id": "cs_test_1", "mode": "subscription", "payment_status": "no_payment_required", "subscription": "sub_late",
	}, webhookSecret); status != 200 {
		t.Fatalf("subscription setup returned %d", status)
	}

	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-card-billing", "portal-work-approvals"),
		[]any{true, true, true, true, true, true, true, true, true})
	op := authenticateExistingMember(t, b, "card-operator")
	if _, err := b.svc.prepareWorkApproval(ctx, op, proposalRequestID); !errors.Is(err, errProposalConflict) {
		t.Fatalf("subscription setup alone qualified for approval: %v", err)
	}

	paid := func(id string, month time.Time) {
		t.Helper()
		if status := sendEvent(t, b, "evt_"+id, "invoice.paid", map[string]any{
			"id": id, "billing_reason": "subscription_cycle", "amount_paid": 12500, "currency": "dkk",
			"created": month.Add(time.Hour).Unix(),
			"parent":  map[string]any{"subscription_details": map[string]any{"subscription": "sub_late"}},
		}, webhookSecret); status != 200 {
			t.Fatalf("payment for %s returned %d", monthPeriod(month), status)
		}
	}
	first := agreedMonth.AddDate(0, 1, 0)
	firstPeriod := monthPeriod(first)
	paid("in_late_first", first)
	paid("in_late_renewal", first.AddDate(0, 1, 0))
	for lang, label := range map[string]string{
		"en": "The first monthly payment covered",
		"da": "Første betaling var for",
	} {
		if got := receipt(t, b, lang); !strings.Contains(got, label+` <time datetime="`+firstPeriod+`">`+firstPeriod+`</time>`) {
			t.Errorf("%s receipt did not name the first paid month", lang)
		}
	}

	approval := savedApproval(t, b, op)
	if approval.Order != order || approval.Period != firstPeriod || approval.Amount != 12500 {
		t.Fatalf("approval did not bind the first paid month: %+v", approval)
	}
	if _, err := migrationDB(t).Exec(ctx, `INSERT INTO portal_charge_reversals(order_id,period,reason,reference)
 VALUES($1,$2,'refunded','ch_late_first')`, order, firstPeriod); err != nil {
		t.Fatal(err)
	}
	if _, valid, err := b.svc.currentWorkApproval(ctx, op, proposalRequestID); err != nil || valid {
		t.Fatalf("reversed first payment preserved approval: valid=%v err=%v", valid, err)
	}
	if _, err := b.svc.prepareWorkApproval(ctx, op, proposalRequestID); !errors.Is(err, errProposalConflict) {
		t.Fatalf("renewal replaced the reversed first payment: %v", err)
	}
}

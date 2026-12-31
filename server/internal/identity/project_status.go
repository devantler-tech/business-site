package identity

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Follow the same continuous hosting periods as the code collection.
const continuingHosting = projectHosting + `, running AS (SELECT h.order_id,h.client_id,h.repository FROM hosting h
 WHERE h.monthly_minor>0 AND (h.ends_at IS NULL OR h.ends_at>statement_timestamp()))`

// A monthly payment can move to another order in this workspace. The
// original receipt and all writes must still refer to the original order.
func (o *projectOrder) readLaterHosting(ctx context.Context, tx pgx.Tx, client string) error {
	if o.End == nil || o.Withdrawn != nil || o.HostingRuns() || o.MonthlyMinor == 0 {
		return nil
	}
	var id string
	err := tx.QueryRow(ctx, `WITH `+continuingHosting+` SELECT p.request_id FROM running h
 JOIN periods p ON (p.client_id,p.repository)=(h.client_id,h.repository)
 JOIN portal_orders o ON o.id=p.order_id
 WHERE h.order_id=$1 AND h.client_id=$2 AND p.placed_at<=statement_timestamp() AND o.collection<>'internal' AND `+currentlyBilling+`
 ORDER BY o.placed_at DESC LIMIT 1`, o.ID, client).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	current, err := readOrderTx(ctx, tx, id, client)
	if err == nil {
		o.LaterHosting = current.ActiveHosting()
	}
	return err
}

// An active final month can have no further payment and no code collection.
type activeHosting struct {
	Internal    bool
	MonthlyFrom time.Time
	End         *orderEnd
	Payment     *monthlyAmount
}

func (o projectOrder) ActiveHosting() *activeHosting {
	if !o.HostingRuns() {
		return o.LaterHosting
	}
	return &activeHosting{Internal: o.Collection == "internal", MonthlyFrom: o.MonthlyFrom, End: o.End, Payment: o.NextMonthlyPayment()}
}

// Hosting starts when the order is placed, even before the first payment.
// Notice takes effect at the next renewal after the last month of service.
func (o projectOrder) HostingRuns() bool {
	return o.MonthlyMinor > 0 && o.billsIn(o.renewalMonth(time.Now()))
}

func (o *projectOrder) DeliveryStage(progress projectProgressPage) requestStage {
	switch {
	case o == nil || o.Withdrawn != nil || o.Completed == nil && !progress.Delivered():
		return ""
	case o.LaterHosting != nil || o.HostingRuns() || progress.CodeHandoff != nil && progress.CodeHandoff.Hosting:
		return "order-hosted"
	default:
		return "order-completed"
	}
}

// NextMonthlyPayment describes the next scheduled renewal. Charges already
// issued, including overdue ones, stay in the payment history.
func (o projectOrder) NextMonthlyPayment() *monthlyAmount {
	if o.LaterHosting != nil {
		return o.LaterHosting.Payment
	}
	month := o.renewalMonth(time.Now()).AddDate(0, 1, 0)
	if o.MonthlyFrom.After(month) {
		month = o.MonthlyFrom
	}
	if o.Collection == "internal" || o.MonthlyMinor == 0 || !o.billsIn(month) {
		return nil
	}
	period := monthPeriod(month)
	gross, _ := o.monthlyPricing(period)
	return &monthlyAmount{Month: period, DKK: gross / 100}
}

func (a monthlyAmount) Date(lang string) string {
	month, _ := time.Parse("2006-01", a.Month)
	return renewalLabel(month, lang)
}

func renewalLabel(month time.Time, lang string) string {
	if lang == "da" {
		return "1. " + paceMonthLabel(month, lang)
	}
	return "1 " + paceMonthLabel(month, lang)
}

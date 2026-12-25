package identity

import (
	"context"
	"log"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// paymentAttention is money the portal cannot settle by itself: a payment to return,
// one that does not match its order, or a subscription that may still charge. It is
// read from the records on each visit and ends when they are in order again.
type paymentAttention struct {
	Kind, Request, Title string
	Reference, Period    string
	Collection           string
	Minor                int64 // to refund or, for a mismatch, the order's own amount
	AfterWithdrawal      bool
	Settled              bool // the amount for the work done is recorded, or nothing is owed
	Withdrawn            *time.Time
}

// DKK is the amount in kroner, with øre only when there are any.
func (a paymentAttention) DKK() string {
	if a.Minor%100 == 0 {
		return strconv.FormatInt(a.Minor/100, 10)
	}
	return strconv.FormatFloat(float64(a.Minor)/100, 'f', 2, 64)
}

func (a paymentAttention) deadline() time.Time {
	return a.Withdrawn.In(copenhagen).AddDate(0, 0, 14)
}

// Deadline is the last day for the refund: 14 days after the withdrawal, also when
// the customer paid later.
func (a paymentAttention) Deadline() string { return a.deadline().Format(time.DateOnly) }

// Overdue reports a deadline before today.
func (a paymentAttention) Overdue() bool {
	return time.Now().In(copenhagen).Format(time.DateOnly) > a.Deadline()
}

// paymentAttentionRows finds the orders that need the operator. $1 and $2 are the
// operator, $3 their membership and $4 one request, or empty for all of them.
//
//   - refund: a withdrawn order still holds more than is owed for the work done. Stripe's
//     refund ends the line. The portal cannot see a bank transfer back, so an invoice's
//     line ends after 60 days.
//   - mismatch: Stripe reported a one-time payment that funds nothing, because its amount
//     or currency is wrong.
//   - subscription: monthly billing has ended here, but Stripe has not confirmed it.
//   - month: a billed month without a matching payment, three days after it was due.
const paymentAttentionRows = `WITH orders AS (
 SELECT o.id,o.request_id,o.collection,o.one_time_minor,o.monthly_minor,o.monthly_from,o.early_start_at,o.placed_at,` + requestCurrentTitle + ` AS title,
  w.withdrawn_at,s.owed_minor,e.last_month,e.source
 FROM portal_orders o JOIN portal_requests q ON q.id=o.request_id` + requestLatestRevision + `
 LEFT JOIN portal_order_withdrawals w ON w.order_id=o.id LEFT JOIN portal_withdrawal_settlements s ON s.order_id=o.id
 LEFT JOIN portal_order_ends e ON e.order_id=o.id
 WHERE o.collection IN ('card','invoice') AND NOT o.company_test_checkout AND ($4='' OR o.request_id=$4)
  AND EXISTS (SELECT 1 FROM portal_memberships m WHERE m.issuer=$1 AND m.subject=$2 AND m.role='operator' AND NOT m.revoked AND ($3='' OR m.incarnation::text=$3))
), attention AS (
 SELECT 'refund' AS kind,o.*,''::text AS reference,''::text AS period,p.paid-coalesce(o.owed_minor,0) AS minor,p.last>o.withdrawn_at AS after_withdrawal,
  o.owed_minor IS NOT NULL OR o.early_start_at IS NULL AS settled
 FROM orders o CROSS JOIN LATERAL (SELECT sum(c.gross_minor)::bigint AS paid,max(c.settled_at) AS last FROM portal_order_charges c
  WHERE c.order_id=o.id AND c.state='settled' AND NOT EXISTS (SELECT 1 FROM portal_charge_reversals v WHERE v.order_id=c.order_id AND v.period=c.period)) p
 WHERE o.withdrawn_at IS NOT NULL AND p.paid>coalesce(o.owed_minor,0)
  AND (o.collection='card' OR greatest(p.last,o.withdrawn_at)>now()-interval '60 days')
 UNION ALL
 SELECT 'mismatch',o.*,c.session_id,'',o.one_time_minor,false,false
 FROM orders o JOIN portal_card_checkouts c ON c.order_id=o.id AND c.purpose='one-time' AND c.state='paid'
 WHERE NOT EXISTS (SELECT 1 FROM portal_order_charges x WHERE x.order_id=o.id AND x.provider_ref=c.session_id)
 UNION ALL
 SELECT 'subscription',o.*,c.subscription_id,'',0,false,false
 FROM orders o JOIN portal_card_checkouts c ON c.order_id=o.id AND c.subscription_id IS NOT NULL
 WHERE o.source IS DISTINCT FROM 'stripe' AND (
  o.withdrawn_at IS NOT NULL AND NOT EXISTS (SELECT 1 FROM portal_withdrawal_cancellations x WHERE x.subscription_id=c.subscription_id)
  OR o.withdrawn_at IS NULL AND o.last_month IS NOT NULL AND NOT EXISTS (SELECT 1 FROM portal_card_cancellations x WHERE x.subscription_id=c.subscription_id))
 UNION ALL
 SELECT 'month',o.*,c.subscription_id,to_char(m.month,'YYYY-MM'),0,false,false
 FROM orders o JOIN portal_card_checkouts c ON c.order_id=o.id AND c.subscription_id IS NOT NULL
 CROSS JOIN LATERAL generate_series(greatest(o.monthly_from::timestamp,date_trunc('month',c.updated_at AT TIME ZONE 'UTC')+interval '1 month'),
  least((now() AT TIME ZONE 'UTC')-interval '3 days',coalesce(o.last_month::timestamp,'infinity')),interval '1 month') AS m(month)
 WHERE o.withdrawn_at IS NULL AND NOT EXISTS (SELECT 1 FROM portal_order_charges x WHERE x.order_id=o.id AND x.period=to_char(m.month,'YYYY-MM') AND x.state='settled')
)
SELECT kind,request_id,title,reference,period,collection,minor,after_withdrawal,settled,withdrawn_at
FROM attention ORDER BY placed_at,request_id COLLATE "C",kind,period LIMIT 100`

// readPaymentAttention lists what the operator has to settle, for one request or all.
func (s *Foundation) readPaymentAttention(ctx context.Context, p Principal, request string) ([]paymentAttention, error) {
	if err := s.triageOperator(ctx, p); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, paymentAttentionRows, p.issuer, p.subject, p.membershipIncarnation, request)
	if err != nil {
		return nil, errTriageStorage
	}
	result, err := pgx.CollectRows(rows, pgx.RowToStructByPos[paymentAttention])
	if err != nil {
		return nil, errTriageStorage
	}
	return result, s.triageOperator(ctx, p)
}

// closeWithdrawnCheckouts asks Stripe to close the payment pages a withdrawn order may
// still have open in another window. Stripe refuses for a page that was just paid, and
// that payment then shows up as one to refund.
func (s *Foundation) closeWithdrawnCheckouts(ctx context.Context, order string) {
	if !s.cardBillingReady(ctx) {
		return
	}
	rows, err := s.pool.Query(ctx, `SELECT c.session_id FROM portal_card_checkouts c JOIN portal_order_withdrawals w ON w.order_id=c.order_id
 WHERE c.order_id=$1 AND c.state='open' ORDER BY c.purpose DESC,c.attempt`, order)
	if err != nil {
		log.Print("portal: the payment pages of a withdrawn order could not be read")
		return
	}
	sessions, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		log.Print("portal: the payment pages of a withdrawn order could not be read")
		return
	}
	for _, session := range sessions {
		if s.cardBilling().Stripe.ExpireCheckout(ctx, session) != nil {
			log.Print("portal: the payment page of a withdrawn order was not closed")
		}
	}
}

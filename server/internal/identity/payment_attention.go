package identity

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// paymentAttention is money the portal cannot settle by itself: a payment to return,
// one that pays for nothing, or a subscription that may still charge. It is
// read from the records on each visit and ends when they are in order again.
type paymentAttention struct {
	Kind, Request, Title string
	Reference, Period    string
	Collection           string
	Minor                int64 // to refund, in the hundredth part of Currency
	Currency             string
	AfterWithdrawal      bool
	Disputed             bool // the customer's bank has a case, which may already return the money
	Settled              bool // the amount for the work done is recorded, or nothing is owed
	Withdrawn            *time.Time
	RefundFailure        string
}

// Amount is the amount to refund.
func (a paymentAttention) Amount(lang string) string {
	if strings.EqualFold(a.Currency, "dkk") {
		return dkkMinor(lang, a.Minor)
	}
	return moneyText(a.Minor, a.Currency)
}

// moneyText names an amount in another currency, with decimals only when there are any.
func moneyText(minor int64, currency string) string {
	if minor%100 == 0 {
		return strconv.FormatInt(minor/100, 10) + " " + strings.ToUpper(currency)
	}
	return strconv.FormatFloat(float64(minor)/100, 'f', 2, 64) + " " + strings.ToUpper(currency)
}

// dkk writes whole kroner for a person to read, such as 36.000 DKK in Danish and
// 36,000 DKK in English. Stored agreements, invoice lines and data for other
// systems keep the plain number.
func dkk(lang string, amount int64) string {
	separator := ","
	if lang == "da" {
		separator = "."
	}
	digits := strconv.FormatInt(amount, 10)
	for i := len(digits) - 3; i > 0 && digits[i-1] != '-'; i -= 3 {
		digits = digits[:i] + separator + digits[i:]
	}
	return digits + " DKK"
}

// dkkMinor writes an amount in øre like dkk, with decimals only when there are any.
func dkkMinor(lang string, minor int64) string {
	if minor < 0 {
		return "-" + dkkMinor(lang, -minor)
	}
	whole, rest := dkk(lang, minor/100), minor%100
	if rest == 0 {
		return whole
	}
	point := "."
	if lang == "da" {
		point = ","
	}
	return fmt.Sprintf("%s%s%02d DKK", strings.TrimSuffix(whole, " DKK"), point, rest)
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

// returnedCardMoney prefers the individual refund totals after a reported failure.
// A lost dispute still comes on top of the refunds.
const returnedCardMoney = `refunds AS (
 SELECT DISTINCT ON (reference) reference,amount_minor,failure_reason
 FROM portal_card_refund_observations ORDER BY reference,seq DESC
), previous_returns AS (
 SELECT reference,max(amount_minor) FILTER (WHERE kind='returned') AS refunded,
  sum(amount_minor) FILTER (WHERE kind='lost')::bigint AS lost
 FROM portal_card_money WHERE kind IN ('returned','lost') GROUP BY reference
), returned AS (
 SELECT reference,coalesce(f.amount_minor,p.refunded,0)+coalesce(p.lost,0) AS minor,coalesce(f.failure_reason,'') AS failure_reason
 FROM previous_returns p FULL JOIN refunds f USING (reference)
)`

// paymentAttentionRows finds the orders that need the operator. $1 and $2 are the
// operator, $3 their membership and $4 one request, or empty for all of them.
//
//   - refund: a withdrawn order still holds more than is owed for the work done. Stripe's
//     refunds end the line. The portal cannot see a bank transfer back, so an invoice's
//     line ends after 60 days.
//   - unfunded: a card payment that pays for nothing (portal_card_money), until all of it
//     is returned. A dispute ends neither line before it is lost: an inquiry moves no
//     money, and a won dispute gives it back.
//   - subscription: monthly billing has ended here, but Stripe has not confirmed it.
//   - pace-end: Stripe billed Pace after it ended or after the month of a withdrawal. Only
//     the excess goes back. The months up to a withdrawal have their own line on the
//     request, because the customer can owe for work done.
//
// The one-row tables are read as subqueries, not joined: they are too small to get
// statistics, and the planner then expects so many joined rows that PostgreSQL spends
// seconds compiling the query on every page.
const paymentAttentionRows = `WITH orders AS (
 SELECT o.id,o.request_id,o.collection,o.early_start_at,o.placed_at,` + requestCurrentTitle + ` AS title,
  (SELECT w.withdrawn_at FROM portal_order_withdrawals w WHERE w.order_id=o.id) AS withdrawn_at,
  (SELECT s.owed_minor FROM portal_withdrawal_settlements s WHERE s.order_id=o.id) AS owed_minor,
  (SELECT e.last_month FROM ` + effectiveOrderEnds + ` e WHERE e.order_id=o.id) AS last_month,
  (SELECT e.source FROM ` + effectiveOrderEnds + ` e WHERE e.order_id=o.id) AS source
 FROM portal_orders o JOIN portal_requests q ON q.id=o.request_id` + requestLatestRevision + `
 WHERE o.collection IN ('card','invoice') AND NOT o.company_test_checkout AND ($4='' OR o.request_id=$4)
  AND ($4<>'' OR NOT ` + projectArchived + `)
  AND EXISTS (SELECT 1 FROM portal_memberships m WHERE m.issuer=$1 AND m.subject=$2 AND m.role='operator' AND NOT m.revoked AND ($3='' OR m.incarnation::text=$3))
), ` + returnedCardMoney + `, attention AS (
 SELECT 'refund' AS kind,o.*,''::text AS reference,''::text AS period,p.held-coalesce(o.owed_minor,0) AS minor,'dkk'::text AS currency,p.last>o.withdrawn_at AS after_withdrawal,p.disputed,
  o.owed_minor IS NOT NULL OR o.early_start_at IS NULL AS settled,coalesce(p.failure_reason,'') AS failure_reason
 FROM orders o CROSS JOIN LATERAL (SELECT sum(c.gross_minor-coalesce(r.minor,0))::bigint AS held,max(c.settled_at) AS last,
  bool_or(EXISTS (SELECT 1 FROM portal_charge_reversals v WHERE v.order_id=c.order_id AND v.period=c.period AND v.reason='disputed')) AS disputed,
  min(r.failure_reason) FILTER (WHERE r.failure_reason<>'') AS failure_reason
  FROM portal_order_charges c LEFT JOIN returned r ON r.reference=c.provider_ref
  WHERE c.order_id=o.id AND c.state='settled' AND c.gross_minor>coalesce(r.minor,0)
   AND NOT EXISTS (SELECT 1 FROM portal_charge_reversals v WHERE v.order_id=c.order_id AND v.period=c.period AND v.reason='refunded' AND r.minor IS NULL)) p
 WHERE o.withdrawn_at IS NOT NULL AND p.held>coalesce(o.owed_minor,0)
  AND (o.collection='card' OR greatest(p.last,o.withdrawn_at)>now()-interval '60 days')
 UNION ALL
 SELECT 'unfunded',o.*,u.reference,u.period,u.amount_minor-coalesce(r.minor,0),u.currency,false,
  EXISTS (SELECT 1 FROM portal_card_money d WHERE d.reference=u.reference AND d.dispute<>''),false,coalesce(r.failure_reason,'')
 FROM orders o JOIN portal_card_money u ON u.order_id=o.id AND u.kind='unfunded' LEFT JOIN returned r ON r.reference=u.reference
 WHERE u.amount_minor>coalesce(r.minor,0)
 UNION ALL
 SELECT 'pace-end',o.*,c.provider_ref,c.period,c.gross_minor-price.gross_minor-coalesce(r.minor,0),'dkk',false,
  EXISTS (SELECT 1 FROM portal_charge_reversals v WHERE v.order_id=c.order_id AND v.period=c.period AND v.reason='disputed'),
  false,coalesce(r.failure_reason,'')
 FROM orders o JOIN portal_order_charges c ON c.order_id=o.id LEFT JOIN returned r ON r.reference=c.provider_ref
 CROSS JOIN LATERAL public.portal_pace_pricing(c.order_id,c.period,clock_timestamp()) price
 WHERE o.collection='card' AND o.withdrawn_at IS NULL AND c.period<>'acceptance' AND c.state='settled'
 AND EXISTS (SELECT 1 FROM portal_pace_agreements p
  LEFT JOIN portal_pace_withdrawals e ON e.change_id=p.id AND e.withdrawn_at<=clock_timestamp() -- as the price above
  WHERE p.order_id=o.id AND to_char(p.effective_month,'YYYY-MM')<=c.period
  AND (p.addon_id='pace-none' AND price.addon_id IS NULL OR to_char(e.withdrawn_at AT TIME ZONE 'UTC','YYYY-MM')<c.period)
  AND NOT EXISTS (SELECT 1 FROM portal_pace_agreements n JOIN portal_pace_withdrawals w ON w.change_id=n.id
   WHERE n.order_id=o.id AND to_char(n.effective_month,'YYYY-MM')<=c.period
    AND to_char(w.withdrawn_at AT TIME ZONE 'UTC','YYYY-MM')>=c.period))
 AND c.gross_minor>price.gross_minor+coalesce(r.minor,0)
 UNION ALL
 SELECT 'subscription',o.*,c.subscription_id,CASE WHEN o.withdrawn_at IS NULL THEN to_char(o.last_month,'YYYY-MM') ELSE '' END,0,'',false,false,false,''
 FROM orders o JOIN portal_card_checkouts c ON c.order_id=o.id AND c.subscription_id IS NOT NULL
 WHERE o.source IS DISTINCT FROM 'stripe' AND (
  o.withdrawn_at IS NOT NULL AND NOT EXISTS (SELECT 1 FROM portal_withdrawal_cancellations x WHERE x.subscription_id=c.subscription_id)
  OR o.withdrawn_at IS NULL AND o.last_month IS NOT NULL AND NOT EXISTS (SELECT 1 FROM ` + effectiveCardCancellations + ` x WHERE x.subscription_id=c.subscription_id))
)
SELECT kind,request_id,title,reference,period,collection,minor,currency,after_withdrawal,disputed,settled,withdrawn_at,failure_reason
FROM attention ORDER BY withdrawn_at,placed_at,request_id COLLATE "C",kind,reference`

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
		call, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := s.cardBilling().Stripe.ExpireCheckout(call, session)
		cancel()
		if err != nil {
			log.Print("portal: the payment page of a withdrawn order was not closed")
		}
	}
}

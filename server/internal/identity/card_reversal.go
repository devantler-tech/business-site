package identity

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/stripe"
	"github.com/jackc/pgx/v5"
)

// cardReversal is a refund or dispute matched to the funded charge it reverses.
type cardReversal struct {
	Order, Period, Reason, Reference string
	Payment                          string // the session or invoice that was paid
	Kind                             string // what portal_card_money keeps: returned, disputed or lost
	Minor                            int64  // refunded so far, or the disputed amount
	PaceRefundLimit                  int64  // an amount up to this limit leaves the rest of the month funded
	FailedRefund                     *stripe.Refund
}

// resolveReversal matches a refund, a new dispute or a lost one to
// one of the portal's own settled card charges. The charge names only its
// PaymentIntent, so Stripe is asked which Checkout Session or invoice that
// paid, and only references the portal stored count. Anything else belongs to
// another integration and is ignored (nil). A payment on one of the portal's
// own sessions that is not funded yet fails, so Stripe retries the event.
func (s *Foundation) resolveReversal(ctx context.Context, event stripe.Event) (*cardReversal, error) {
	var r cardReversal
	var intent string
	var refunded int64
	switch event.Type {
	case "charge.refunded":
		var c stripe.Charge
		if json.Unmarshal(event.Data.Object, &c) != nil || c.ID == "" {
			return nil, errors.New("card billing: malformed charge")
		}
		if c.AmountRefunded <= 0 {
			return nil, nil
		}
		intent, refunded = c.PaymentIntent, c.AmountRefunded
		r = cardReversal{Reason: "refunded", Reference: c.ID, Kind: "returned", Minor: refunded}
	case "refund.failed":
		var refund stripe.Refund
		if json.Unmarshal(event.Data.Object, &refund) != nil || refund.ID == "" || refund.Charge == "" || refund.Amount <= 0 || refund.Status != "failed" {
			return nil, errors.New("card billing: malformed failed refund")
		}
		intent = refund.PaymentIntent
		r = cardReversal{Reference: refund.Charge, FailedRefund: &refund}
	case "charge.dispute.created", "charge.dispute.closed":
		var d stripe.Dispute
		if json.Unmarshal(event.Data.Object, &d) != nil || d.ID == "" || d.Amount <= 0 {
			return nil, errors.New("card billing: malformed dispute")
		}
		intent = d.PaymentIntent
		r = cardReversal{Reason: "disputed", Reference: d.ID, Kind: "disputed", Minor: d.Amount}
		// Only a lost dispute takes the money for good; some are lost when they open.
		switch {
		case d.Status == "lost":
			r.Kind = "lost"
		case event.Type == "charge.dispute.closed":
			return nil, nil
		}
	}
	if intent == "" {
		return nil, nil
	}
	refs, err := s.cardBilling().Stripe.PaymentReferences(ctx, intent)
	if err != nil {
		return nil, err
	}
	// Refunding withdrawn or ended Pace leaves the rest of its month paid.
	err = s.pool.QueryRow(ctx, `SELECT c.order_id,c.period,c.provider_ref,CASE WHEN $2::bigint>0 AND EXISTS (
 SELECT 1 FROM portal_pace_agreements p LEFT JOIN portal_pace_withdrawals w ON w.change_id=p.id
 WHERE p.order_id=c.order_id AND (p.addon_id='pace-none' OR p.early_start_at IS NOT NULL AND w.change_id IS NOT NULL)
 AND c.period<>'acceptance' AND to_char(p.effective_month,'YYYY-MM')<=c.period)
 THEN greatest(c.gross_minor-(SELECT gross_minor FROM public.portal_pace_pricing(c.order_id,c.period,clock_timestamp())),0) ELSE 0 END
 FROM portal_order_charges c JOIN portal_orders o ON o.id=c.order_id
 WHERE o.collection='card' AND c.state='settled' AND c.provider_ref=ANY($1) ORDER BY c.period LIMIT 1`, refs, refunded).Scan(&r.Order, &r.Period, &r.Payment, &r.PaceRefundLimit)
	if errors.Is(err, pgx.ErrNoRows) {
		// A payment that pays for nothing.
		var currency string
		err = s.pool.QueryRow(ctx, `SELECT order_id,reference,currency FROM portal_card_money WHERE kind='unfunded' AND reference=ANY($1) LIMIT 1`, refs).Scan(&r.Order, &r.Payment, &currency)
		if err == nil {
			if r.FailedRefund != nil && r.FailedRefund.Currency != currency {
				return nil, errors.New("card billing: failed refund currency mismatch")
			}
			return &r, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return nil, errTriageStorage
		}
		ours, err := s.ownsUnfundedPayment(ctx, refs)
		if err != nil {
			return nil, err
		}
		if ours {
			return nil, errors.New("card billing: reversed payment not funded yet")
		}
		return nil, nil
	}
	if err != nil {
		return nil, errTriageStorage
	}
	if r.FailedRefund != nil && r.FailedRefund.Currency != "dkk" {
		return nil, errors.New("card billing: failed refund currency mismatch")
	}
	return &r, nil
}

// reconcileCardRefund uses the current individual refund states once a failure
// has been reported. The old charge total alone cannot say which attempts it
// includes. Serialize each payment's observations, including later charge
// webhooks, so delayed deliveries cannot restore a failed refund to the total.
// cspell:words hashtextextended
func (s *Foundation) reconcileCardRefund(ctx context.Context, tx pgx.Tx, eventID string, r *cardReversal) (int64, error) {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('portal-card-refund:' || $1,0))`, r.Payment); err != nil {
		return 0, errTriageStorage
	}
	var observedCharge string
	err := tx.QueryRow(ctx, `SELECT charge FROM portal_card_refund_observations WHERE reference=$1 ORDER BY seq DESC LIMIT 1`, r.Payment).Scan(&observedCharge)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, errTriageStorage
	}
	if observedCharge == "" && r.FailedRefund == nil {
		return r.Minor, nil
	}
	if observedCharge != "" && observedCharge != r.Reference {
		return 0, errors.New("card billing: a different charge was already reconciled for this payment")
	}
	refunds, err := s.cardBilling().Stripe.ListChargeRefunds(ctx, r.Reference)
	if err != nil {
		return 0, err
	}
	var amount int64
	var reason string
	failedEventSeen := r.FailedRefund == nil
	for _, refund := range refunds {
		switch refund.Status {
		case "succeeded", "pending", "requires_action":
			if refund.Amount > math.MaxInt64-amount {
				return 0, errors.New("card billing: refund total out of range")
			}
			amount += refund.Amount
		case "failed":
			if reason == "" {
				reason = refundFailureReason(refund.FailureReason)
			}
			if failed := r.FailedRefund; failed != nil && failed.ID == refund.ID && failed.Amount == refund.Amount &&
				failed.Currency == refund.Currency && failed.PaymentIntent == refund.PaymentIntent {
				failedEventSeen = true
			}
		case "canceled":
		default:
			return 0, errors.New("card billing: unknown refund status")
		}
	}
	if !failedEventSeen || reason == "" {
		return 0, errors.New("card billing: refund failure not yet visible in Stripe")
	}
	if _, err := tx.Exec(ctx, `INSERT INTO portal_card_refund_observations(event_id,order_id,reference,charge,amount_minor,failure_reason)
 VALUES($1,$2,$3,$4,$5,$6)`, eventID, r.Order, r.Payment, r.Reference, amount, reason); err != nil {
		return 0, errTriageStorage
	}
	return amount, nil
}

func refundFailureReason(reason string) string {
	switch reason {
	case "charge_for_pending_refund_disputed", "declined", "expired_or_canceled_card", "insufficient_funds", "lost_or_stolen_card", "merchant_request":
		return reason
	default:
		return "unknown"
	}
}

// ownsUnfundedPayment reports whether references with no settled charge yet
// are still the portal's own: one of its one-time Checkout Sessions, or an
// invoice of one of its subscriptions, known or carrying the portal's order
// marker. Their funding event has not arrived yet, so the reversal waits.
func (s *Foundation) ownsUnfundedPayment(ctx context.Context, refs []string) (bool, error) {
	var ours bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM portal_card_checkouts WHERE session_id=ANY($1) AND purpose='one-time')`, refs).Scan(&ours); err != nil {
		return false, errTriageStorage
	}
	for _, ref := range refs {
		if ours || !strings.HasPrefix(ref, "in_") {
			continue
		}
		invoice, err := s.cardBilling().Stripe.GetInvoice(ctx, ref)
		if err != nil {
			return false, err
		}
		if invoice.Parent.SubscriptionDetails.Metadata["portal_order"] != "" {
			ours = true
			continue
		}
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM portal_card_checkouts WHERE subscription_id=$1)`, invoice.SubscriptionID()).Scan(&ours); err != nil {
			return false, errTriageStorage
		}
	}
	return ours, nil
}

// applyReversal records that a funded charge no longer funds its order. The
// charge keeps its settlement; the reversal is its own immutable record.
func applyReversal(ctx context.Context, tx pgx.Tx, r *cardReversal) error {
	if r == nil {
		return nil
	}
	dispute := ""
	if r.Reason == "disputed" {
		dispute = r.Reference
	}
	if _, err := tx.Exec(ctx, `INSERT INTO portal_card_money(order_id,reference,kind,amount_minor,dispute) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, r.Order, r.Payment, r.Kind, r.Minor, dispute); err != nil {
		return errTriageStorage
	}
	// A returned one-time payment leaves room for the right one only
	// when the acceptance is unpaid. An extra payment has no period.
	if _, err := tx.Exec(ctx, `WITH `+returnedCardMoney+` UPDATE portal_card_checkouts c SET state='closed',updated_at=clock_timestamp()
 FROM portal_card_money m JOIN returned r USING (reference)
 WHERE c.session_id=$1 AND c.state='paid' AND m.reference=c.session_id AND m.kind='unfunded' AND m.period='acceptance' AND m.amount_minor<=r.minor`, r.Payment); err != nil {
		return errTriageStorage
	}
	if r.Period == "" || r.Kind == "returned" && r.Minor <= r.PaceRefundLimit {
		return nil
	}
	// The charge lock serializes this with a work approval's funding check.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM portal_order_charges WHERE order_id=$1 AND period=$2 FOR UPDATE`, r.Order, r.Period); err != nil {
		return errTriageStorage
	}
	if _, err := tx.Exec(ctx, `INSERT INTO portal_charge_reversals(order_id,period,reason,reference) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, r.Order, r.Period, r.Reason, r.Reference); err != nil {
		return errTriageStorage
	}
	return nil
}

// applySubscriptionDeleted records the end of an order's monthly billing when
// Stripe ends its subscription, unless an operator already ended it. The last
// billed month is the one the subscription had paid in advance when it ended.
func applySubscriptionDeleted(ctx context.Context, tx pgx.Tx, raw json.RawMessage) error {
	var sub stripe.Subscription
	if err := json.Unmarshal(raw, &sub); err != nil || sub.ID == "" {
		return errors.New("card billing: malformed subscription")
	}
	o, _, err := cardCheckoutBy(ctx, tx, "subscription_id", sub.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		// A portal subscription whose Checkout completion has not arrived yet
		// fails, so Stripe retries this event; anything else is not ours.
		if sub.Metadata["portal_order"] != "" {
			return errors.New("card billing: ended subscription not yet known")
		}
		return nil
	}
	if err != nil {
		return errTriageStorage
	}
	ended := time.Now().UTC()
	if sub.EndedAt > 0 {
		ended = time.Unix(sub.EndedAt, 0).UTC()
	}
	// The planned end is kept beside it. Stripe can send the same end twice.
	if _, err = tx.Exec(ctx, `UPDATE portal_card_checkouts SET subscription_ended_at=$2 WHERE subscription_id=$1 AND subscription_ended_at IS NULL`, sub.ID, ended); err != nil {
		return errTriageStorage
	}
	// Only the month calculation looks back across the renewal boundary.
	// Keep the actual Stripe time on every confirmation.
	last := billingMonth("card", ended)
	if sub.EndedAt > 0 {
		last = billingMonth("card", ended.Add(-time.Second))
	}
	var unexpected bool // no end was agreed, or Stripe stopped before the agreed one
	err = tx.QueryRow(ctx, `WITH ended AS (INSERT INTO portal_order_ends(order_id,last_month,source) VALUES($1,$2,'stripe') ON CONFLICT(order_id) DO NOTHING RETURNING order_id)
 SELECT (EXISTS (SELECT 1 FROM ended) OR EXISTS (SELECT 1 FROM `+effectiveOrderEnds+` e WHERE e.order_id=$1 AND e.last_month>$2))
  AND NOT EXISTS (SELECT 1 FROM portal_order_withdrawals WHERE order_id=$1)`, o.ID, last).Scan(&unexpected)
	if err != nil {
		return errTriageStorage
	}
	if unexpected {
		lang, err := orderLanguage(ctx, tx, o.ID)
		if err != nil {
			return err
		}
		subject, body := stripeEndText(o.ID, lang)
		if err = queueEndingMail(ctx, tx, o.ID, "card-stopped", lang, subject, body); err != nil {
			return err
		}
	}
	// An end or withdrawal the portal asked for is now confirmed, also when the
	// operator had to do it in the Stripe Dashboard.
	if _, err = tx.Exec(ctx, `INSERT INTO portal_card_cancellations(subscription_id,order_id,cancel_at)
 SELECT $1,e.order_id,$3::timestamptz FROM `+effectiveOrderEnds+` e WHERE e.order_id=$2 AND e.source<>'stripe' AND NOT e.earlier ON CONFLICT DO NOTHING`, sub.ID, o.ID, ended); err != nil {
		return errTriageStorage
	}
	if _, err = tx.Exec(ctx, `INSERT INTO portal_earlier_card_cancellations(subscription_id,order_id,cancel_at)
 SELECT $1,order_id,$3::timestamptz FROM portal_earlier_order_ends WHERE order_id=$2 ON CONFLICT DO NOTHING`, sub.ID, o.ID, ended); err != nil {
		return errTriageStorage
	}
	if _, err = tx.Exec(ctx, `INSERT INTO portal_withdrawal_cancellations(subscription_id,order_id,cancel_at) SELECT $1,order_id,$3::timestamptz FROM portal_order_withdrawals WHERE order_id=$2 ON CONFLICT DO NOTHING`, sub.ID, o.ID, ended); err != nil {
		return errTriageStorage
	}
	return nil
}

// scheduleSubscriptionEnd ends a newly recorded subscription whose order was
// already ended or withdrawn, for example when its Checkout completed after
// the operator's decision or the client's withdrawal.
func (s *Foundation) scheduleSubscriptionEnd(ctx context.Context, subscription string) error {
	var order string
	err := s.pool.QueryRow(ctx, `SELECT order_id FROM portal_card_checkouts WHERE subscription_id=$1`, subscription).Scan(&order)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return errTriageStorage
	}
	return s.scheduleCardEnd(ctx, order)
}

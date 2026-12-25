package identity

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/stripe"
	"github.com/jackc/pgx/v5"
)

// cardReversal is a refund or dispute matched to the funded charge it reverses.
type cardReversal struct {
	Order, Period, Reason, Reference string
	Unmatched                        string // the session of a refunded payment that funded nothing
}

// resolveReversal matches a charge.refunded or charge.dispute.created event to
// one of the portal's own settled card charges. The charge names only its
// PaymentIntent, so Stripe is asked which Checkout Session or invoice that
// paid, and only references the portal stored count. Anything else belongs to
// another integration and is ignored (nil). A payment on one of the portal's
// own sessions that is not funded yet fails, so Stripe retries the event.
func (s *Foundation) resolveReversal(ctx context.Context, event stripe.Event) (*cardReversal, error) {
	var reason, reference, intent string
	var refunded, amount int64
	switch event.Type {
	case "charge.refunded":
		var c stripe.Charge
		if json.Unmarshal(event.Data.Object, &c) != nil || c.ID == "" {
			return nil, errors.New("card billing: malformed charge")
		}
		if c.AmountRefunded <= 0 {
			return nil, nil
		}
		reason, reference, intent, refunded, amount = "refunded", c.ID, c.PaymentIntent, c.AmountRefunded, c.Amount
	case "charge.dispute.created":
		var d stripe.Dispute
		if json.Unmarshal(event.Data.Object, &d) != nil || d.ID == "" {
			return nil, errors.New("card billing: malformed dispute")
		}
		reason, reference, intent = "disputed", d.ID, d.PaymentIntent
	}
	if intent == "" {
		return nil, nil
	}
	refs, err := s.cardBilling().Stripe.PaymentReferences(ctx, intent)
	if err != nil {
		return nil, err
	}
	r := cardReversal{Reason: reason, Reference: reference}
	// Refunding withdrawn Pace leaves the rest of its month paid.
	var paceOnly bool
	err = s.pool.QueryRow(ctx, `SELECT c.order_id,c.period,$2::bigint>0 AND EXISTS (
 SELECT 1 FROM portal_pace_agreements p JOIN portal_pace_withdrawals w ON w.change_id=p.id
 WHERE p.order_id=c.order_id AND p.early_start_at IS NOT NULL AND c.period<>'acceptance' AND to_char(p.effective_month,'YYYY-MM')<=c.period)
 AND $2<=c.gross_minor-(SELECT gross_minor FROM public.portal_pace_pricing(c.order_id,c.period,clock_timestamp()))
 FROM portal_order_charges c JOIN portal_orders o ON o.id=c.order_id
 WHERE o.collection='card' AND c.state='settled' AND c.provider_ref=ANY($1) ORDER BY c.period LIMIT 1`, refs, refunded).Scan(&r.Order, &r.Period, &paceOnly)
	if errors.Is(err, pgx.ErrNoRows) {
		session, err := s.unmatchedPayment(ctx, refs)
		if err != nil {
			return nil, err
		}
		if session != "" {
			if refunded == 0 || refunded < amount {
				return nil, nil
			}
			r.Unmatched = session
			return &r, nil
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
	if paceOnly {
		return nil, nil
	}
	return &r, nil
}

// unmatchedPayment finds a one-time session that was paid but funded nothing, because
// its amount or currency was wrong. Its payment event has already been applied.
func (s *Foundation) unmatchedPayment(ctx context.Context, refs []string) (string, error) {
	var session string
	if err := s.pool.QueryRow(ctx, `SELECT coalesce((SELECT c.session_id FROM portal_card_checkouts c WHERE c.session_id=ANY($1) AND c.purpose='one-time' AND c.state='paid'
 AND NOT EXISTS (SELECT 1 FROM portal_order_charges x WHERE x.order_id=c.order_id AND x.provider_ref=c.session_id) LIMIT 1),'')`, refs).Scan(&session); err != nil {
		return "", errTriageStorage
	}
	return session, nil
}

// ownsUnfundedPayment reports whether references with no settled charge yet
// are still the portal's own: one of its one-time Checkout Sessions, or an
// invoice of one of its subscriptions, known or carrying the portal's order
// marker. Their funding event has not arrived yet, so the reversal waits. An invoice
// for a month after the order's end or a withdrawal never funds one, so its refund
// is not waited for.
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
		var after bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM portal_card_checkouts c WHERE c.subscription_id=$1 AND (
 EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=c.order_id)
 OR EXISTS (SELECT 1 FROM portal_order_ends e WHERE e.order_id=c.order_id AND to_char(e.last_month,'YYYY-MM')<$2)))`,
			invoice.SubscriptionID(), monthPeriod(billingMonth("card", time.Unix(invoice.Created, 0)))).Scan(&after); err != nil {
			return false, errTriageStorage
		}
		if after {
			continue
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
	if r.Unmatched != "" {
		// The customer can pay the right amount in a new session.
		if _, err := tx.Exec(ctx, `UPDATE portal_card_checkouts c SET state='closed',updated_at=clock_timestamp() WHERE session_id=$1 AND state='paid'
 AND NOT EXISTS (SELECT 1 FROM portal_order_charges x WHERE x.order_id=c.order_id AND x.period='acceptance' AND x.state='settled')`, r.Unmatched); err != nil {
			return errTriageStorage
		}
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
		ended = time.Unix(sub.EndedAt, 0).UTC().Add(-time.Second)
	}
	last := time.Date(ended.Year(), ended.Month(), 1, 0, 0, 0, 0, time.UTC)
	if _, err = tx.Exec(ctx, `INSERT INTO portal_order_ends(order_id,last_month,source) VALUES($1,$2,'stripe') ON CONFLICT(order_id) DO NOTHING`, o.ID, last); err != nil {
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
	if err = s.scheduleCardEnd(ctx, order); err != nil {
		return err
	}
	return s.endWithdrawnSubscription(ctx, order)
}

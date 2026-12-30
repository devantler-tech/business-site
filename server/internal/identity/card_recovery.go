package identity

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/jackc/pgx/v5"
)

// Keep the renewal worker independent of a slow checkout or cancellation.
func (s *Foundation) runCardRecovery(ctx context.Context) {
	tick := time.NewTicker(cardPaceWorkerInterval)
	defer tick.Stop()
	for ctx.Err() == nil {
		// Give each operation its own deadline. A fixed pass deadline could
		// spend every tick on the same first few stalled orders.
		if err := s.syncCardRecovery(ctx); err != nil && ctx.Err() == nil {
			log.Print("portal: card billing is awaiting confirmation")
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// syncCardRecovery finishes what a stopped request or a failed reply left open.
// It takes no run lock: that would keep one of the pool's few connections while
// Stripe answers. Two replicas may therefore do the same work, and every step
// allows it: Stripe repeats an end, a removal or a closed page without a second
// effect, and an extra payment page is never shown and only expires.
func (s *Foundation) syncCardRecovery(ctx context.Context) error {
	if !s.cardBillingReady(ctx) {
		return nil
	}
	return errors.Join(s.retryCardEnds(ctx, 30*time.Second), s.startMissingCheckouts(ctx))
}

// An end survives the HTTP request. Select only missing confirmations, then
// use the same gated operations as the original request. A signed expiry or
// completion (not the result of an expiry request) closes a payment page, and
// a page past its time cannot be paid any more.
func (s *Foundation) retryCardEnds(ctx context.Context, timeout time.Duration) error {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT c.order_id, w.order_id IS NOT NULL
 FROM portal_card_checkouts c
 LEFT JOIN portal_order_withdrawals w ON w.order_id=c.order_id
 WHERE (w.order_id IS NOT NULL AND ((c.state='open' AND c.expires_at>$1) OR
   (c.subscription_id IS NOT NULL AND NOT EXISTS (
     SELECT 1 FROM portal_withdrawal_cancellations y WHERE y.subscription_id=c.subscription_id))))
 OR (w.order_id IS NULL AND c.subscription_id IS NOT NULL AND c.subscription_ended_at IS NULL AND (
   (EXISTS (SELECT 1 FROM portal_order_ends e WHERE e.order_id=c.order_id)
    AND NOT EXISTS (SELECT 1 FROM `+effectiveCardCancellations+` x WHERE x.subscription_id=c.subscription_id))
   OR EXISTS (SELECT 1 FROM portal_addon_ends a WHERE a.order_id=c.order_id
     AND NOT EXISTS (SELECT 1 FROM portal_addon_removals r WHERE r.order_id=a.order_id AND r.addon_id=a.addon_id))))
 ORDER BY c.order_id`, s.cardBilling().Now())
	if err != nil {
		return errTriageStorage
	}
	type dueEnd struct {
		Order     string
		Withdrawn bool
	}
	orders, err := pgx.CollectRows(rows, pgx.RowToStructByPos[dueEnd])
	if err != nil {
		return errTriageStorage
	}
	var result error
	for _, end := range orders {
		if ctx.Err() != nil || !s.cardBillingReady(ctx) {
			break
		}
		call, cancel := context.WithTimeout(ctx, timeout)
		result = errors.Join(result, s.scheduleCardEnd(call, end.Order))
		cancel()
		call, cancel = context.WithTimeout(ctx, timeout)
		if end.Withdrawn {
			s.closeWithdrawnCheckouts(call, end.Order)
		} else {
			result = errors.Join(result, s.scheduleAddonRemovals(call, end.Order))
		}
		cancel()
	}
	return result
}

// An order is saved before Stripe is asked for its payment pages. Prepare a page
// that is still missing afterwards. The first two minutes belong to the
// customer's own request. After a day, or once a page has expired, only the
// customer starts a payment, with the button on the order.
const (
	missingCheckoutAfter = 2 * time.Minute
	missingCheckoutUntil = 24 * time.Hour
)

func (s *Foundation) startMissingCheckouts(ctx context.Context) error {
	portal := s.portal.Load()
	if portal == nil {
		return nil
	}
	now := s.cardBilling().Now()
	// The confirmation remembers the language of the order.
	rows, err := s.pool.Query(ctx, `SELECT o.id,CASE WHEN m.subject LIKE 'Ordrebekræftelse%' THEN 'da' ELSE 'en' END
 FROM portal_orders o JOIN portal_mail_outbox m ON m.order_id=o.id AND m.kind='order-confirmation'
 WHERE o.collection='card' AND o.appointment_reservation_id IS NULL AND o.placed_at BETWEEN $1 AND $2
 AND NOT EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=o.id)
 AND ((o.one_time_minor>0 AND NOT EXISTS (SELECT 1 FROM portal_card_checkouts c WHERE c.order_id=o.id AND c.purpose='one-time'))
 OR (o.monthly_minor>0 AND NOT EXISTS (SELECT 1 FROM portal_order_ends e WHERE e.order_id=o.id)
 AND NOT EXISTS (SELECT 1 FROM portal_card_checkouts c WHERE c.order_id=o.id AND c.purpose='monthly')))
 ORDER BY o.placed_at,o.id`, now.Add(-missingCheckoutUntil), now.Add(-missingCheckoutAfter))
	if err != nil {
		return errTriageStorage
	}
	type missing struct{ Order, Language string }
	orders, err := pgx.CollectRows(rows, pgx.RowToStructByPos[missing])
	if err != nil {
		return errTriageStorage
	}
	var result error
	for _, order := range orders {
		if ctx.Err() != nil {
			break
		}
		call, cancel := context.WithTimeout(ctx, 30*time.Second)
		result = errors.Join(result, s.startCheckouts(call, order.Order, *portal, order.Language, true))
		cancel()
	}
	return result
}

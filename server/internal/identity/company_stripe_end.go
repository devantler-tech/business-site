package identity

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

type companyCheckoutEnd struct {
	Session, Subscription string
}

// endCompanyCheckouts applies an already recorded order end or withdrawal.
// The query can only return sessions owned by the company's sandbox.
func (s *Foundation) endCompanyCheckouts(ctx context.Context, order string) error {
	cfg := s.companyStripe.Load()
	if cfg == nil || !s.ready(ctx) {
		return ErrDenied
	}
	pendingErr := s.finishClosingCompanyCheckouts(ctx, cfg, order)
	var checkouts []companyCheckoutEnd
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// The cancellation is already committed. Wait for any earlier creation
		// to publish its sessions before deciding which ones to expire.
		if err := lockCompanyCheckouts(ctx, tx, order); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT c.session_id,coalesce(c.subscription_id,'')
 FROM portal_company_stripe_checkouts c JOIN portal_orders o ON o.id=c.order_id AND o.company_test_checkout
 LEFT JOIN portal_order_withdrawals w ON w.order_id=o.id
 LEFT JOIN portal_order_ends e ON e.order_id=o.id
 WHERE c.order_id=$1 AND c.state<>'closed'
   AND (w.order_id IS NOT NULL OR (c.purpose='monthly' AND e.order_id IS NOT NULL))
   AND (c.purpose='monthly' OR c.state<>'paid')`, order)
		if err != nil {
			return err
		}
		checkouts, err = pgx.CollectRows(rows, pgx.RowToStructByPos[companyCheckoutEnd])
		return err
	})
	if err != nil {
		return errTriageStorage
	}
	for _, checkout := range checkouts {
		if checkout.Subscription == "" {
			closed, err := cfg.Client.CloseSandboxCheckout(ctx, checkout.Session, order)
			if err != nil {
				return err
			}
			checkout.Subscription = closed.Subscription
			if closed.Status == "expired" {
				if _, err := s.pool.Exec(ctx, `UPDATE portal_company_stripe_checkouts SET state='closed'
 WHERE session_id=$1 AND state='open'`, checkout.Session); err != nil {
					return errTriageStorage
				}
			}
		}
		if checkout.Subscription == "" {
			continue
		}
		if err := s.endCompanySubscription(ctx, cfg, order, checkout.Subscription); err != nil {
			return err
		}
	}
	return pendingErr
}

// A checkout may have finished, or the customer shortened the notice, while
// the sandbox was replying. Recheck after each scheduled end.
func (s *Foundation) endCompanySubscription(ctx context.Context, cfg *CompanyStripeCheckout, order, subscription string) error {
	var scheduled time.Time
	for {
		var last *time.Time
		if err := s.pool.QueryRow(ctx, `SELECT (SELECT e.last_month FROM `+effectiveOrderEnds+` e
 WHERE e.order_id=$1 AND NOT EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=$1))`, order).Scan(&last); err != nil {
			return errTriageStorage
		}
		if last == nil || !last.AddDate(0, 1, 0).After(cfg.Now()) {
			confirmed, err := cfg.Client.CancelSubscriptionNow(ctx, subscription)
			if err != nil {
				return err
			}
			return s.recordCompanyEnd(ctx, order, subscription, confirmed)
		}
		at := last.AddDate(0, 1, 0)
		if scheduled.Equal(at) {
			return s.recordCompanyEnd(ctx, order, subscription, scheduled)
		}
		confirmed, err := cfg.Client.CancelSubscriptionAt(ctx, subscription, at)
		if err != nil || !confirmed.Equal(at) {
			return errTriageStorage
		}
		scheduled = at
	}
}

// A subscription can end before the first paid cycle, leaving the Checkout
// in processing. A late reply must not move an earlier confirmed end back.
func (s *Foundation) recordCompanyEnd(ctx context.Context, order, subscription string, at time.Time) error {
	if !s.companyStripeEnabled(ctx) || at.IsZero() {
		return ErrDenied
	}
	if _, err := s.pool.Exec(ctx, "SELECT public.portal_confirm_company_end($1,$2,$3)", order, subscription, at); err != nil {
		return errTriageStorage
	}
	return nil
}

func (s *Foundation) finishClosingCompanyCheckouts(ctx context.Context, cfg *CompanyStripeCheckout, order string) error {
	type checkoutAttempt struct {
		Purpose string
		Number  int
	}
	rows, err := s.pool.Query(ctx, `SELECT i.purpose,i.attempt FROM portal_company_stripe_checkout_intents i
 WHERE i.order_id=$1
 AND (EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=i.order_id)
      OR (i.purpose='monthly' AND EXISTS (SELECT 1 FROM portal_order_ends e WHERE e.order_id=i.order_id)))
 AND NOT EXISTS (SELECT 1 FROM portal_company_stripe_checkouts c WHERE c.order_id=i.order_id AND c.purpose=i.purpose AND c.attempt=i.attempt)`, order)
	if err != nil {
		return errTriageStorage
	}
	pending, err := pgx.CollectRows(rows, pgx.RowToStructByPos[checkoutAttempt])
	if err != nil {
		return errTriageStorage
	}
	var result error
	for _, attempt := range pending {
		result = errors.Join(result, s.finishCompanyCheckout(ctx, cfg, order, attempt.Purpose, attempt.Number, true))
	}
	return result
}

// The operator's retry form and the sandbox removal use the same pending set.
const companyAddonRemovalsQuery = `SELECT c.subscription_id,e.addon_id FROM portal_addon_ends e
 JOIN portal_company_stripe_checkouts c ON c.order_id=e.order_id AND c.purpose='monthly' AND c.subscription_id IS NOT NULL
 WHERE e.order_id=$1 AND c.state<>'closed'
   AND NOT EXISTS (SELECT 1 FROM ` + effectiveOrderEnds + ` x WHERE x.order_id=e.order_id AND x.last_month<=e.last_month)
   AND NOT EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=e.order_id)
   AND NOT EXISTS (SELECT 1 FROM portal_addon_removals r WHERE r.order_id=e.order_id AND r.addon_id=e.addon_id)`

// removeCompanySubscriptionAddons applies already recorded add-on ends only
// to the corresponding test subscription.
func (s *Foundation) removeCompanySubscriptionAddons(ctx context.Context, order string) error {
	cfg := s.companyStripe.Load()
	if cfg == nil || !s.ready(ctx) {
		return ErrDenied
	}
	pending, err := s.pendingAddonRemovals(ctx, order, companyAddonRemovalsQuery)
	if err != nil {
		return err
	}
	for _, changed := range pending {
		if err := cfg.Client.RemoveSubscriptionAddon(ctx, changed.Subscription, changed.Addon); err != nil {
			return err
		}
		if err := s.recordAddonRemoval(ctx, order, changed.Addon); err != nil {
			return err
		}
	}
	return nil
}

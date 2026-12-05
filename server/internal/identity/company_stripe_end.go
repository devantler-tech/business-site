package identity

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

type companyCheckoutEnd struct {
	Session, Subscription string
	Withdrawn             bool
	LastMonth             *time.Time
}

// endCompanyCheckouts applies an already recorded order end or withdrawal.
// The query can only return sessions owned by the company's sandbox.
func (s *Foundation) endCompanyCheckouts(ctx context.Context, order string) error {
	cfg := s.companyStripe.Load()
	if cfg == nil || !s.ready(ctx) {
		return ErrDenied
	}
	var checkouts []companyCheckoutEnd
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// The cancellation is already committed. Wait for any earlier creation
		// to publish its sessions before deciding which ones to expire.
		if err := lockCompanyCheckouts(ctx, tx, order); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT c.session_id,coalesce(c.subscription_id,''),w.order_id IS NOT NULL,e.last_month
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
		var cancelAt time.Time
		if !checkout.Withdrawn && checkout.LastMonth != nil {
			cancelAt = checkout.LastMonth.AddDate(0, 1, 0)
		}
		if !cancelAt.After(cfg.Now()) {
			if _, err := cfg.Client.CancelSubscriptionNow(ctx, checkout.Subscription); err != nil {
				return err
			}
		} else {
			confirmed, err := cfg.Client.CancelSubscriptionAt(ctx, checkout.Subscription, cancelAt)
			if err != nil || !confirmed.Equal(cancelAt) {
				return errTriageStorage
			}
		}
	}
	return nil
}

// removeCompanySubscriptionAddons applies already recorded add-on ends only
// to the corresponding test subscription.
func (s *Foundation) removeCompanySubscriptionAddons(ctx context.Context, order string) error {
	cfg := s.companyStripe.Load()
	if cfg == nil || !s.ready(ctx) {
		return ErrDenied
	}
	rows, err := s.pool.Query(ctx, `SELECT c.subscription_id,e.addon_id FROM portal_addon_ends e
 JOIN portal_company_stripe_checkouts c ON c.order_id=e.order_id AND c.purpose='monthly' AND c.subscription_id IS NOT NULL
 WHERE e.order_id=$1 AND c.state<>'closed'
   AND NOT EXISTS (SELECT 1 FROM portal_order_ends x WHERE x.order_id=e.order_id)
   AND NOT EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=e.order_id)
   AND NOT EXISTS (SELECT 1 FROM portal_addon_removals r WHERE r.order_id=e.order_id AND r.addon_id=e.addon_id)`, order)
	if err != nil {
		return errTriageStorage
	}
	pending, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ Subscription, Addon string }])
	if err != nil {
		return errTriageStorage
	}
	for _, changed := range pending {
		if err := cfg.Client.RemoveSubscriptionAddon(ctx, changed.Subscription, changed.Addon); err != nil {
			return err
		}
		if _, err := s.pool.Exec(ctx, `INSERT INTO portal_addon_removals(order_id,addon_id) VALUES($1,$2) ON CONFLICT DO NOTHING`, order, changed.Addon); err != nil {
			return errTriageStorage
		}
	}
	return nil
}

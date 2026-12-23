package identity

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/devantler-tech/business-site/server/internal/stripe"
	"github.com/jackc/pgx/v5"
)

// dueCardPaceReversions are the withdrawn changes Stripe may still charge from
// the renewal in $1. One that missed its own renewal stays due. The newest comes
// first, since each earlier bill builds on the one before it.
const dueCardPaceReversions = `SELECT o.id,o.request_id,o.client_id,r.change_id
 FROM portal_card_pace_reversions r JOIN portal_pace_agreements p ON p.id=r.change_id JOIN portal_orders o ON o.id=p.order_id
 WHERE r.renew_month<=$1 AND ($2::text='' OR r.change_id=$2)
 AND NOT EXISTS (SELECT 1 FROM portal_card_pace_reversion_applications a WHERE a.change_id=r.change_id)
 AND NOT EXISTS (SELECT 1 FROM portal_order_ends e WHERE e.order_id=o.id AND e.last_month<$1)
 AND NOT EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=o.id)
 ORDER BY p.accepted_at DESC,p.id COLLATE "C" DESC`

func (s *Foundation) syncCardPaceReversions(ctx context.Context, cfg *CardBilling) error {
	rows, err := s.pool.Query(ctx, dueCardPaceReversions, billingMonth("card", cfg.Now()).AddDate(0, 1, 0), "")
	if err != nil {
		return errTriageStorage
	}
	due, err := pgx.CollectRows(rows, pgx.RowToStructByPos[cardPaceCandidate])
	if err != nil {
		return errTriageStorage
	}
	var result error
	failed := map[string]bool{}
	for _, entry := range due {
		if failed[entry.Order] {
			continue
		}
		if !s.cardPaceReady(ctx) {
			return result
		}
		call, cancel := context.WithTimeout(ctx, 40*time.Second)
		err := s.revertCardPace(call, cfg, entry)
		failed[entry.Order] = err != nil
		result = errors.Join(result, err)
		cancel()
	}
	return result
}

// revertCardPace returns the subscription to the bill without the withdrawn
// change. The withdrawal is the provider's marker, so a retry changes nothing.
func (s *Foundation) revertCardPace(ctx context.Context, cfg *CardBilling, candidate cardPaceCandidate) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errTriageStorage
	}
	defer rollbackProposalWrite(ctx, tx)
	if err := lockProposalRequest(ctx, tx, candidate.Request); err != nil {
		return err
	}
	renewal := billingMonth("card", cfg.Now()).AddDate(0, 1, 0)
	var due cardPaceCandidate
	err = tx.QueryRow(ctx, dueCardPaceReversions, renewal, candidate.Change).
		Scan(&due.Order, &due.Request, &due.Workspace, &due.Change)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && due != candidate {
		return nil
	}
	if err != nil {
		return errTriageStorage
	}
	o, err := readOrderTx(ctx, tx, due.Request, due.Workspace)
	if err != nil {
		return err
	}
	job := stripe.PaceChange{Order: o.ID, TaxRate: cfg.TaxRate, RenewAt: renewal, Undo: true}
	if err := tx.QueryRow(ctx, `SELECT i.subscription_id,w.id,w.withdrawn_at
 FROM portal_card_pace_reversions r JOIN portal_card_pace_intents i ON i.change_id=r.change_id
 JOIN portal_pace_withdrawals w ON w.change_id=r.change_id WHERE r.change_id=$1`, due.Change).
		Scan(&job.Subscription, &job.Agreement, &job.ReadyAt); err != nil {
		return errTriageStorage
	}
	if o.End != nil && o.End.CancelAt != nil {
		job.CancelAt = *o.End.CancelAt
	}
	if o.PaceChanges, err = stripePaceChanges(ctx, tx, o, due.Change); err != nil {
		return err
	}
	period := monthPeriod(job.RenewAt)
	before, beforeAddons := o.monthlyPricing(period)
	o.PaceChanges = slices.DeleteFunc(o.PaceChanges, func(entry orderPaceChange) bool { return entry.ID == due.Change })
	after, afterAddons := o.monthlyPricing(period)
	job.Before = checkoutLines("", before, beforeAddons, "da", true)
	job.After = checkoutLines("", after, afterAddons, "da", true)
	// A later change can already have replaced the withdrawn one.
	if !slices.Equal(job.Before, job.After) {
		api, ok := cfg.Stripe.(cardPaceAPI)
		if !ok || !s.cardPaceReady(ctx) || s.cardBilling() != cfg {
			return ErrDenied
		}
		if index := slices.IndexFunc(afterAddons, isPaceAddon); index >= 0 {
			earlier := afterAddons[index]
			if job.Price, err = api.ResolvePacePrice(ctx, earlier.ID, earlier.UnitMinor); err != nil {
				return errors.New("card billing: the price before the withdrawn Pace is unavailable")
			}
		}
		if err := api.ApplyPaceChange(ctx, job, cfg.Now); err != nil {
			return errors.New("card billing: the withdrawn Pace is awaiting removal from the subscription")
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO portal_card_pace_reversion_applications(change_id) VALUES($1)`, due.Change); err != nil {
		return errTriageStorage
	}
	if err := tx.Commit(ctx); err != nil {
		return errTriageStorage
	}
	return nil
}

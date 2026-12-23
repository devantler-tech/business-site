package identity

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/devantler-tech/business-site/server/internal/stripe"
	"github.com/jackc/pgx/v5"
)

// dueCardPaceReversions are the withdrawn changes Stripe still charges. The
// month bounds match dueCardPace: a missed renewal needs the operator.
const dueCardPaceReversions = `SELECT o.id,o.request_id,o.client_id,r.change_id
 FROM portal_card_pace_reversions r JOIN portal_pace_agreements p ON p.id=r.change_id JOIN portal_orders o ON o.id=p.order_id
 WHERE r.renew_month BETWEEN $1 AND $2 AND ($3::text='' OR r.change_id=$3)
 AND NOT EXISTS (SELECT 1 FROM portal_card_pace_reversion_applications a WHERE a.change_id=r.change_id)
 AND NOT EXISTS (SELECT 1 FROM portal_order_ends e WHERE e.order_id=o.id AND e.last_month<r.renew_month)
 AND NOT EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=o.id)
 ORDER BY r.renew_month,r.change_id`

func (s *Foundation) syncCardPaceReversions(ctx context.Context, cfg *CardBilling) error {
	month := billingMonth("card", cfg.Now())
	rows, err := s.pool.Query(ctx, dueCardPaceReversions, month, month.AddDate(0, 1, 0), "")
	if err != nil {
		return errTriageStorage
	}
	due, err := pgx.CollectRows(rows, pgx.RowToStructByPos[cardPaceCandidate])
	if err != nil {
		return errTriageStorage
	}
	var result error
	for _, entry := range due {
		if !s.cardPaceReady(ctx) {
			return result
		}
		call, cancel := context.WithTimeout(ctx, 40*time.Second)
		result = errors.Join(result, s.revertCardPace(call, cfg, entry))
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
	month := billingMonth("card", cfg.Now())
	var due cardPaceCandidate
	err = tx.QueryRow(ctx, dueCardPaceReversions, month, month.AddDate(0, 1, 0), candidate.Change).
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
	job := stripe.PaceChange{Order: o.ID, TaxRate: cfg.TaxRate}
	if err := tx.QueryRow(ctx, `SELECT i.subscription_id,w.id,w.withdrawn_at,r.renew_month
 FROM portal_card_pace_reversions r JOIN portal_card_pace_intents i ON i.change_id=r.change_id
 JOIN portal_pace_withdrawals w ON w.change_id=r.change_id WHERE r.change_id=$1`, due.Change).
		Scan(&job.Subscription, &job.Agreement, &job.ReadyAt, &job.RenewAt); err != nil {
		return errTriageStorage
	}
	job.Unconfirmed = slices.ContainsFunc(o.PaceChanges, func(entry orderPaceChange) bool {
		return entry.ID == due.Change && entry.AwaitingCardUpdate
	})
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

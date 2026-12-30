package identity

import (
	"context"
	"errors"
	"log"
	"slices"
	"time"

	"github.com/devantler-tech/business-site/server/internal/stripe"
	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

const cardPaceWorkerInterval = time.Minute

// Leave the worker two poll intervals before any Stripe change becomes unsafe.
const cardPaceConfirmationLeadTime = stripe.PaceRenewalLeadTime + 2*cardPaceWorkerInterval

type cardPaceAPI interface {
	ResolvePacePrice(ctx context.Context, name, tier string, amount int64) (string, error)
	ApplyPaceChange(ctx context.Context, change stripe.PaceChange, clock func() time.Time) error
}

func (s *Foundation) cardPaceReady(ctx context.Context) bool {
	if !s.cardBillingReady(ctx) {
		return false
	}
	cfg := s.cardBilling()
	if cfg == nil {
		return false
	}
	if _, ok := cfg.Stripe.(cardPaceAPI); !ok {
		return false
	}
	enabled, err := s.flags.BooleanValue(ctx, "portal-card-pace", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled && ctx.Err() == nil
}

func (s *Foundation) recordCardPaceIntent(ctx context.Context, tx pgx.Tx, order, change string, quote paceChangeReview, accepted time.Time) error {
	var subscriptions []string
	err := tx.QueryRow(ctx, `SELECT ARRAY(SELECT subscription_id FROM portal_card_checkouts
 WHERE order_id=$1 AND purpose='monthly' AND state='paid' AND subscription_id IS NOT NULL FOR SHARE)`,
		order).Scan(&subscriptions)
	if err != nil {
		return errTriageStorage
	}
	if len(subscriptions) != 1 || !s.cardPaceReady(ctx) {
		return ErrDenied
	}
	price := ""
	if !quote.Ending() {
		api, ok := s.cardBilling().Stripe.(cardPaceAPI)
		if !ok {
			return ErrDenied
		}
		price, err = api.ResolvePacePrice(ctx, quote.Selected.Title("da"), quote.Selected.ID, quote.Selected.Price*100)
		if err != nil {
			return errOrderConfirmation
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO portal_card_pace_intents(change_id,order_id,subscription_id,price_id,ready_at)
 VALUES($1,$2,$3,$4,$5)`, change, order, subscriptions[0], price, accepted); err != nil {
		return errTriageStorage
	}
	return nil
}

type cardPaceCandidate struct {
	Order, Request, Workspace, Change string
}

// Select the last agreement that applies by the next renewal, then bound its
// effective month. An older end must keep superseding a later scheduled purchase
// after the end falls outside the retry window. A change agreed after a
// withdrawal waits until Stripe no longer has the withdrawn one.
const dueCardPace = `SELECT latest.order_id,o.request_id,o.client_id,latest.change_id FROM (
 SELECT DISTINCT ON (p.order_id) p.order_id,i.change_id,p.accepted_at,
        CASE WHEN p.early_start_at IS NULL THEN coalesce(n.withdrawal_ends_at,i.ready_at) ELSE i.ready_at END AS ready_at,CASE WHEN p.early_start_at IS NULL THEN coalesce(n.effective_month,p.effective_month) ELSE p.effective_month END AS effective_month
 FROM portal_card_pace_intents i JOIN portal_pace_agreements p ON p.id=i.change_id
 LEFT JOIN portal_pace_notice_receipts n ON n.change_id=p.id
 WHERE (NOT p.notice_required OR p.early_start_at IS NOT NULL OR n.change_id IS NOT NULL)
 AND CASE WHEN p.early_start_at IS NULL THEN coalesce(n.effective_month,p.effective_month) ELSE p.effective_month END<=$2
 AND ($3::text='' OR p.order_id=$3)
 AND NOT EXISTS (SELECT 1 FROM portal_pace_withdrawals w WHERE w.change_id=p.id)
 ORDER BY p.order_id,p.accepted_at DESC,p.id COLLATE "C" DESC
) latest JOIN portal_orders o ON o.id=latest.order_id
WHERE o.collection='card' AND NOT o.company_test_checkout AND latest.effective_month>=$1 AND latest.ready_at<=$4
AND NOT EXISTS (SELECT 1 FROM portal_card_pace_applications a WHERE a.change_id=latest.change_id)
AND NOT EXISTS (SELECT 1 FROM portal_card_pace_reversions r JOIN portal_pace_withdrawals w ON w.change_id=r.change_id
 JOIN portal_pace_agreements e ON e.id=r.change_id WHERE e.order_id=latest.order_id AND w.withdrawn_at<=latest.accepted_at
 AND NOT EXISTS (SELECT 1 FROM portal_card_pace_reversion_applications ra WHERE ra.change_id=r.change_id))
ORDER BY latest.ready_at,latest.change_id`

func cardPaceMonthArgs(now time.Time, order string) []any {
	month := billingMonth("card", now)
	return []any{month, month.AddDate(0, 1, 0), order, now}
}

// SyncCardPace applies accepted changes in their renewal window. Each agreement
// and any observed provider application survive worker restarts.
func (s *Foundation) SyncCardPace(ctx context.Context) error {
	if !s.cardPaceReady(ctx) {
		return nil
	}
	cfg := s.cardBilling()
	started := s.syncPaceChoices(ctx, "card", "")
	rows, err := s.pool.Query(ctx, dueCardPace, cardPaceMonthArgs(cfg.Now(), "")...)
	if err != nil {
		return errTriageStorage
	}
	due, err := pgx.CollectRows(rows, pgx.RowToStructByPos[cardPaceCandidate])
	if err != nil {
		return errTriageStorage
	}
	result := started
	for _, entry := range due {
		if !s.cardPaceReady(ctx) {
			return result
		}
		call, cancel := context.WithTimeout(ctx, 40*time.Second)
		if err := s.applyCardPace(call, cfg, entry); err != nil {
			result = errors.Join(result, err, s.confirmEarlierCardPace(call, cfg, entry))
		}
		cancel()
	}
	return errors.Join(result, s.syncCardPaceReversions(ctx, cfg))
}

func (s *Foundation) applyCardPace(ctx context.Context, cfg *CardBilling, candidate cardPaceCandidate) error {
	args := func() []any { return cardPaceMonthArgs(cfg.Now(), candidate.Order) }
	return s.sendCardPace(ctx, cfg, candidate, dueCardPace, args, false)
}

// earlierCardPace are the changes agreed before the one in $2 that the portal
// has not seen at Stripe.
const earlierCardPace = `SELECT p.order_id,o.request_id,o.client_id,i.change_id
FROM portal_card_pace_intents i JOIN portal_pace_agreements p ON p.id=i.change_id
JOIN portal_pace_agreements later ON later.id=$2 AND later.order_id=p.order_id
JOIN portal_orders o ON o.id=p.order_id
WHERE p.order_id=$1 AND ($3::text='' OR p.id=$3) AND (p.accepted_at,p.id COLLATE "C")<(later.accepted_at,later.id COLLATE "C")
AND NOT EXISTS (SELECT 1 FROM portal_pace_withdrawals w WHERE w.change_id=p.id)
AND NOT EXISTS (SELECT 1 FROM portal_card_pace_applications a WHERE a.change_id=p.id)
ORDER BY p.accepted_at DESC,p.id COLLATE "C" DESC`

// confirmEarlierCardPace runs when Stripe does not have the bill the latest
// change starts from. Stripe can have made an earlier change whose answer was
// lost. Once that one is recorded, the next try starts from the right bill.
func (s *Foundation) confirmEarlierCardPace(ctx context.Context, cfg *CardBilling, latest cardPaceCandidate) error {
	rows, err := s.pool.Query(ctx, earlierCardPace, latest.Order, latest.Change, "")
	if err != nil {
		return errTriageStorage
	}
	earlier, err := pgx.CollectRows(rows, pgx.RowToStructByPos[cardPaceCandidate])
	if err != nil {
		return errTriageStorage
	}
	for _, entry := range earlier {
		args := func() []any { return []any{latest.Order, latest.Change, entry.Change} }
		// Stripe names one change at most, so the others are expected to fail.
		_ = s.sendCardPace(ctx, cfg, entry, earlierCardPace, args, true)
	}
	return nil
}

// sendCardPace makes the candidate's change at Stripe and records it. With
// confirm it only records a change that Stripe already has.
func (s *Foundation) sendCardPace(ctx context.Context, cfg *CardBilling, candidate cardPaceCandidate, query string, args func() []any, confirm bool) error {
	return s.changeDueCardPace(ctx, candidate, query, args, "portal_card_pace_applications", func(tx pgx.Tx, o projectOrder) (bool, error) {
		if o.ID != candidate.Order || o.Withdrawn != nil || o.End != nil && o.End.EndedAt != nil {
			return false, nil
		}
		job, err := readCardPaceJob(ctx, tx, o, candidate.Change, cfg.TaxRate)
		if err != nil || !o.billsIn(job.RenewAt) {
			return false, err
		}
		job.Confirm = confirm
		// During notice, keep the agreed renewal and Stripe's cancellation date.
		if o.End != nil && o.End.CancelAt != nil {
			job.CancelAt = *o.End.CancelAt
		}
		if !s.cardPaceReady(ctx) || s.cardBilling() != cfg {
			return false, nil
		}
		api, ok := cfg.Stripe.(cardPaceAPI)
		if !ok {
			return false, ErrDenied
		}
		if err := api.ApplyPaceChange(ctx, job, cfg.Now); err != nil {
			return false, errors.New("card billing: Pace renewal change is awaiting provider confirmation")
		}
		return true, nil
	})
}

// changeDueCardPace locks the candidate's request and, if the query still finds
// the candidate due, runs change. A change that reports true is recorded in the
// applied table. The arguments are read under the lock, after any wait for it.
func (s *Foundation) changeDueCardPace(ctx context.Context, candidate cardPaceCandidate, query string, args func() []any, applied string,
	change func(pgx.Tx, projectOrder) (bool, error),
) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errTriageStorage
	}
	defer rollbackProposalWrite(ctx, tx)
	if err := lockProposalRequest(ctx, tx, candidate.Request); err != nil {
		return err
	}
	var due cardPaceCandidate
	err = tx.QueryRow(ctx, query, args()...).Scan(&due.Order, &due.Request, &due.Workspace, &due.Change)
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
	if changed, err := change(tx, o); err != nil || !changed {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO `+pgx.Identifier{applied}.Sanitize()+`(change_id) VALUES($1)`, due.Change); err != nil {
		return errTriageStorage
	}
	if err := tx.Commit(ctx); err != nil {
		return errTriageStorage
	}
	return nil
}

func readCardPaceJob(ctx context.Context, tx pgx.Tx, o projectOrder, change, tax string) (stripe.PaceChange, error) {
	if o.VAT.Reverse() {
		tax = ""
	}
	job := stripe.PaceChange{Order: o.ID, Agreement: change, TaxRate: tax}
	err := tx.QueryRow(ctx, `SELECT i.subscription_id,i.price_id,CASE WHEN p.early_start_at IS NULL THEN coalesce(n.withdrawal_ends_at,i.ready_at) ELSE i.ready_at END
 FROM portal_card_pace_intents i JOIN portal_pace_agreements p ON p.id=i.change_id
 LEFT JOIN portal_pace_notice_receipts n ON n.change_id=i.change_id
 JOIN portal_card_checkouts c ON (c.subscription_id,c.order_id)=(i.subscription_id,i.order_id)
 WHERE i.change_id=$1 AND i.order_id=$2 AND c.state='paid' AND c.purpose='monthly' FOR SHARE OF c`,
		change, o.ID).Scan(&job.Subscription, &job.Price, &job.ReadyAt)
	if err != nil {
		return stripe.PaceChange{}, errTriageStorage
	}
	index := slices.IndexFunc(o.PaceChanges, func(entry orderPaceChange) bool { return entry.ID == change })
	if index < 0 {
		return stripe.PaceChange{}, errTriageStorage
	}
	agreement := o.PaceChanges[index]
	job.RenewAt = agreement.billingMonth().UTC()
	if job.RenewAt.IsZero() || (!agreement.Ending() && agreement.EarlyStart == nil && job.ReadyAt.Before(agreement.withdrawalDeadline("card"))) {
		return stripe.PaceChange{}, errTriageStorage
	}
	if o.PaceChanges, err = stripePaceChanges(ctx, tx, o, ""); err != nil {
		return stripe.PaceChange{}, err
	}
	period := monthPeriod(job.RenewAt)
	before, beforeAddons := o.monthlyPricing(period)
	o.PaceChanges = append(o.PaceChanges, agreement)
	after, afterAddons := o.monthlyPricing(period)
	if after > agreement.MonthlyMinor {
		return stripe.PaceChange{}, errPaceReviewChanged
	}
	job.Before = checkoutLines("", before, beforeAddons, "da", true)
	job.After = checkoutLines("", after, afterAddons, "da", true)
	return job, nil
}

// stripePaceChanges are the changes Stripe has now: every applied one, also a
// withdrawn one until it is undone there. An unconfirmed change named in also
// counts as applied.
func stripePaceChanges(ctx context.Context, tx pgx.Tx, o projectOrder, also string) ([]orderPaceChange, error) {
	rows, err := tx.Query(ctx, `SELECT a.change_id FROM portal_card_pace_applications a
 JOIN portal_card_pace_intents i ON i.change_id=a.change_id WHERE i.order_id=$1
 AND NOT EXISTS (SELECT 1 FROM portal_card_pace_reversion_applications r WHERE r.change_id=a.change_id)`, o.ID)
	if err != nil {
		return nil, errTriageStorage
	}
	applied, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, errTriageStorage
	}
	var changes []orderPaceChange
	for _, entry := range o.PaceChanges {
		if entry.ID == also || slices.Contains(applied, entry.ID) {
			entry.Withdrawn = nil
			changes = append(changes, entry)
		}
	}
	return changes, nil
}

// RunCardPace bounds each provider call and stops with the portal's background workers.
func (s *Foundation) RunCardPace(ctx context.Context) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.runCardRecovery(ctx)
	}()
	defer func() { <-done }()
	timer := time.NewTicker(cardPaceWorkerInterval)
	defer timer.Stop()
	for {
		if err := s.SyncCardPace(ctx); err != nil {
			log.Print("portal: card Pace changes are awaiting confirmation")
		}
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}

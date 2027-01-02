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
	AppliedPaceChange(ctx context.Context, subscription, order string) (string, error)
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
// effective month. An end stays due until Stripe has removed Pace or the
// hosting itself has ended. After a withdrawal, wait for Stripe to
// remove the withdrawn change before applying a new one.
const dueCardPace = `SELECT latest.order_id,o.request_id,o.client_id,latest.change_id FROM (
 SELECT DISTINCT ON (p.order_id) p.order_id,i.change_id,p.accepted_at,p.addon_id,
        CASE WHEN p.early_start_at IS NULL THEN coalesce(n.withdrawal_ends_at,i.ready_at) ELSE i.ready_at END AS ready_at,CASE WHEN p.early_start_at IS NULL THEN coalesce(n.effective_month,p.effective_month) ELSE p.effective_month END AS effective_month
 FROM portal_card_pace_intents i JOIN portal_pace_agreements p ON p.id=i.change_id
 LEFT JOIN portal_pace_notice_receipts n ON n.change_id=p.id
 WHERE (NOT p.notice_required OR p.early_start_at IS NOT NULL OR n.change_id IS NOT NULL)
 AND CASE WHEN p.early_start_at IS NULL THEN coalesce(n.effective_month,p.effective_month) ELSE p.effective_month END<=$2
 AND ($3::text='' OR p.order_id=$3)
 AND NOT EXISTS (SELECT 1 FROM portal_pace_withdrawals w WHERE w.change_id=p.id)
 ORDER BY p.order_id,p.accepted_at DESC,p.id COLLATE "C" DESC
) latest JOIN portal_orders o ON o.id=latest.order_id
WHERE o.collection='card' AND NOT o.company_test_checkout AND latest.ready_at<=$4
AND (latest.effective_month>=$1 OR latest.addon_id='pace-none')
AND NOT EXISTS (SELECT 1 FROM ` + effectiveOrderEnds + ` e WHERE e.order_id=o.id AND e.last_month<$1)
AND NOT EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=o.id)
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
		err := s.confirmSupersededPace(call, cfg, entry)
		if err == nil {
			err = s.applyCardPace(call, cfg, entry)
		}
		result = errors.Join(result, err)
		cancel()
	}
	return errors.Join(result, s.syncCardPaceReversions(ctx, cfg))
}

// beginCardPace holds the candidate's request until the worker is done with it.
func (s *Foundation) beginCardPace(ctx context.Context, candidate cardPaceCandidate) (pgx.Tx, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, errTriageStorage
	}
	if err := lockProposalRequest(ctx, tx, candidate.Request); err != nil {
		rollbackProposalWrite(ctx, tx)
		return nil, err
	}
	return tx, nil
}

// confirmSupersededPace records an earlier change that Stripe applied while its
// reply was lost. The change that replaced it then starts from the bill Stripe
// really has, and an invoice with the earlier change can still be matched.
func (s *Foundation) confirmSupersededPace(ctx context.Context, cfg *CardBilling, candidate cardPaceCandidate) error {
	tx, err := s.beginCardPace(ctx, candidate)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	var subscription string
	var waiting []string
	err = tx.QueryRow(ctx, `SELECT i.subscription_id,array_agg(i.change_id) FROM portal_card_pace_intents i
 WHERE i.order_id=$1 AND i.change_id<>$2
 AND NOT EXISTS (SELECT 1 FROM portal_card_pace_applications a WHERE a.change_id=i.change_id)
 AND NOT EXISTS (SELECT 1 FROM portal_pace_withdrawals w WHERE w.change_id=i.change_id)
 GROUP BY i.subscription_id`, candidate.Order, candidate.Change).Scan(&subscription, &waiting)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return errTriageStorage
	}
	api, ok := cfg.Stripe.(cardPaceAPI)
	if !ok || !s.cardPaceReady(ctx) || s.cardBilling() != cfg {
		return ErrDenied
	}
	applied, err := api.AppliedPaceChange(ctx, subscription, candidate.Order)
	if err != nil {
		return errors.New("card billing: an earlier Pace change is awaiting provider confirmation")
	}
	if !slices.Contains(waiting, applied) {
		return nil
	}
	if _, err := tx.Exec(ctx, `INSERT INTO portal_card_pace_applications(change_id) VALUES($1)`, applied); err != nil {
		return errTriageStorage
	}
	if err := tx.Commit(ctx); err != nil {
		return errTriageStorage
	}
	return nil
}

func (s *Foundation) applyCardPace(ctx context.Context, cfg *CardBilling, candidate cardPaceCandidate) error {
	args := func() []any { return cardPaceMonthArgs(cfg.Now(), candidate.Order) }
	return s.changeDueCardPace(ctx, candidate, dueCardPace, args, "portal_card_pace_applications", func(tx pgx.Tx, o projectOrder) (bool, error) {
		if o.ID != candidate.Order || o.Withdrawn != nil || o.End != nil && o.End.EndedAt != nil {
			return false, nil
		}
		now := cfg.Now()
		job, err := readCardPaceJob(ctx, tx, o, candidate.Change, cfg.TaxRate, now)
		if err != nil || !o.billsIn(job.RenewAt) {
			return false, err
		}
		if job.Price == "" && o.lastBillSettled() {
			return false, nil
		}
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
		cutoff := job.RenewAt.Add(-stripe.PaceRenewalLeadTime)
		if job.Price == "" && !now.Before(cutoff) && (now.Before(job.RenewAt) || !job.ReadyAt.Before(cutoff)) {
			return false, nil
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
	tx, err := s.beginCardPace(ctx, candidate)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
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

func readCardPaceJob(ctx context.Context, tx pgx.Tx, o projectOrder, change, tax string, now time.Time) (stripe.PaceChange, error) {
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
	// Once the invoice exists, remove Pace from the next editable renewal.
	// Undo also accepts a subscription already corrected after a lost reply.
	if agreement.Ending() && !now.Before(job.RenewAt) {
		next := billingMonth("card", now).AddDate(0, 1, 0)
		if o.billsIn(next) {
			job.RenewAt, job.Undo = next, true
		}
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

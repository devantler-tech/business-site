package identity

import (
	"context"
	"errors"
	"time"

	"github.com/devantler-tech/business-site/server/internal/stripe"
	"github.com/jackc/pgx/v5"
)

const companyCheckoutAttemptMetadata = "portal_company_checkout_attempt"

// Leave time for an in-flight call before Stripe can prune the key at 24 hours.
const companyCheckoutIntentColumns = `i.purpose,i.attempt,i.stripe_key,i.selection,i.expected_minor,
 i.prepared_at>clock_timestamp()-interval '23 hours 59 minutes'`

type companyCheckoutIntent struct {
	Purpose   string
	Attempt   int
	Key       string
	Selection stripe.Checkout
	Expected  int64
	Retryable bool
}

func (i *companyCheckoutIntent) scan(row pgx.Row) error {
	return row.Scan(&i.Purpose, &i.Attempt, &i.Key, &i.Selection, &i.Expected, &i.Retryable)
}

// finishCompanyCheckout replays only the exact committed provider request.
// Cancellation can recover an unresolved creation so it can then close that
// session. An ordinary checkout may only proceed while its purpose is active.
func (s *Foundation) finishCompanyCheckout(ctx context.Context, cfg *CompanyStripeCheckout, order, purpose string, attempt int, closing bool) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockCompanyCheckouts(ctx, tx, order); err != nil {
			return err
		}
		var stopped, known bool
		err := tx.QueryRow(ctx, `SELECT
 EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=$1) OR
 ($2='monthly' AND EXISTS (SELECT 1 FROM portal_order_ends e WHERE e.order_id=$1)),
 EXISTS (SELECT 1 FROM portal_company_stripe_checkouts c WHERE c.order_id=$1 AND c.purpose=$2 AND c.attempt=$3)`,
			order, purpose, attempt).Scan(&stopped, &known)
		if err != nil {
			return errTriageStorage
		}
		if stopped != closing || known {
			return nil
		}
		if !closing && !s.companyStripeEnabled(ctx) {
			return ErrDenied
		}
		var intent companyCheckoutIntent
		if err := intent.scan(tx.QueryRow(ctx, `SELECT `+companyCheckoutIntentColumns+`
 FROM portal_company_stripe_checkout_intents i WHERE i.order_id=$1 AND i.purpose=$2 AND i.attempt=$3`, order, purpose, attempt)); err != nil {
			return errTriageStorage
		}
		if !intent.Retryable {
			// A delayed signed event can still reconcile this attempt. A newer
			// provider call here could create a second payable session.
			return errTriageStorage
		}
		created, err := cfg.Client.CreateCheckout(ctx, intent.Key, intent.Selection)
		if err != nil {
			return err
		}
		return recordCompanyCheckoutSession(ctx, tx, order, intent, created, false)
	})
}

func recordCompanyCheckoutSession(ctx context.Context, tx pgx.Tx, order string, intent companyCheckoutIntent, session stripe.Session, fromEvent bool) error {
	if session.ExpiresAt <= 0 {
		return errTriageStorage
	}
	state, href := "open", session.URL
	if fromEvent {
		state, href = "processing", ""
	}
	if _, err := tx.Exec(ctx, `INSERT INTO portal_company_stripe_checkouts
 (session_id,order_id,purpose,attempt,checkout_url,expected_minor,expires_at,state)
 VALUES($1,$2,$3,$4,NULLIF($5,''),$6,$7,$8)`, session.ID, order, intent.Purpose,
		intent.Attempt, href, intent.Expected, time.Unix(session.ExpiresAt, 0), state); err != nil {
		return errTriageStorage
	}
	return nil
}

// recoverCompanyCheckoutEvent binds a signed event to the exact pending
// provider request, including after its idempotency key is too old to replay.
func recoverCompanyCheckoutEvent(ctx context.Context, tx pgx.Tx, session stripe.Session) (companyCheckoutIntent, error) {
	var intent companyCheckoutIntent
	err := intent.scan(tx.QueryRow(ctx, `SELECT `+companyCheckoutIntentColumns+`
 FROM portal_company_stripe_checkout_intents i WHERE i.order_id=$1 AND i.stripe_key=$2`,
		session.ClientReferenceID, session.Metadata[companyCheckoutAttemptMetadata]))
	if errors.Is(err, pgx.ErrNoRows) {
		return intent, err
	}
	if err != nil || session.LiveMode == nil || *session.LiveMode || session.Mode != intent.Selection.Mode {
		return intent, errTriageStorage
	}
	return intent, recordCompanyCheckoutSession(ctx, tx, session.ClientReferenceID, intent, session, true)
}

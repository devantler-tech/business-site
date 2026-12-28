package identity

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

type reviewInvitationCandidate struct {
	reference, subject string
}

func (s *Foundation) reviewInvitationDispatchReady(ctx context.Context) bool {
	if !s.reviewInvitationQueueReady(ctx) {
		return false
	}
	on, err := s.flags.BooleanValue(ctx, "portal-review-invitation-dispatch", false, openfeature.NewEvaluationContext("", nil))
	return on && err == nil && s.reviewInvitationQueueReady(ctx)
}

// SendQueuedReviewInvitations checks the ordering account's current verified
// address. A durable attempt is recorded before submitting anything to SMTP.
func (s *Foundation) SendQueuedReviewInvitations(ctx context.Context, address string,
	send func(context.Context, string, string, string, string) error) error {
	if !s.reviewInvitationDispatchReady(ctx) {
		return nil
	}
	if s.customers == nil || send == nil || !mail.ValidReviewInvitationAddress(address) {
		return errors.New("review invitations: dispatch is not configured")
	}
	rows, err := s.pool.Query(ctx, `SELECT reference,subject FROM public.portal_review_invitation_candidates($1)`, s.broker.issuer)
	if err != nil {
		return errTriageStorage
	}
	candidates, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (reviewInvitationCandidate, error) {
		var candidate reviewInvitationCandidate
		err := row.Scan(&candidate.reference, &candidate.subject)
		return candidate, err
	})
	if err != nil {
		return errTriageStorage
	}
	var failures []error
	for _, candidate := range candidates {
		if ctx.Err() != nil {
			break
		}
		if err := s.sendReviewInvitation(ctx, address, candidate, send); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (s *Foundation) sendReviewInvitation(ctx context.Context, address string, candidate reviewInvitationCandidate,
	send func(context.Context, string, string, string, string) error) error {
	if !s.reviewInvitationDispatchReady(ctx) {
		return nil
	}
	id := customerAccountID(candidate.subject)
	var account customeridentity.Account
	var lookupErr error
	if id != "" && s.isCustomerSignIn(candidate.subject) {
		account, lookupErr = s.customers.Account(ctx, id)
	}
	verified := lookupErr == nil && id != "" && account.ID == id && account.EmailVerified
	if verified {
		// Somebody who has left gets no invitation. Their objection may be gone
		// by now, see purgeReviewInvitations.
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM portal_memberships WHERE issuer=$1 AND subject=$2)`,
			s.broker.issuer, candidate.subject).Scan(&verified); err != nil {
			return errTriageStorage
		}
	}
	attempt, err := s.prepareReviewInvitation(ctx, candidate, verified)
	if err != nil {
		return err
	}
	if lookupErr != nil {
		return errors.New("review invitations: could not verify the ordering account")
	}
	if attempt == 0 || !s.reviewInvitationDispatchReady(ctx) || ctx.Err() != nil {
		return nil
	}
	locale := "en-GB"
	language, _, _ := strings.Cut(strings.ToLower(account.PreferredLanguage), "-")
	if language == "da" {
		locale = "da-DK"
	}
	err = send(ctx, address, account.Email, candidate.reference, locale)
	// Only the SMTP adapter may classify a refusal as safe to retry. An
	// interrupted attempt or an unconfirmed outcome stays held for review.
	if err != nil && !errors.Is(err, mail.ErrReviewInvitationRefused) {
		return mail.ErrDeliveryUnconfirmed
	}
	var recorded bool
	if finishErr := s.pool.QueryRow(ctx, `SELECT public.portal_finish_review_invitation($1::uuid,$2,$3)`,
		candidate.reference, attempt, err == nil).Scan(&recorded); finishErr != nil || !recorded {
		return errTriageStorage
	}
	if err != nil {
		return mail.ErrReviewInvitationRefused
	}
	return nil
}

func (s *Foundation) prepareReviewInvitation(ctx context.Context, candidate reviewInvitationCandidate, verified bool) (int, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, errTriageStorage
	}
	defer rollbackProposalWrite(ctx, tx)
	var attempt int
	err = tx.QueryRow(ctx, `SELECT public.portal_prepare_review_invitation($1::uuid,$2,$3,$4)`,
		candidate.reference, s.broker.issuer, candidate.subject, verified).Scan(&attempt)
	if err != nil {
		return 0, errTriageStorage
	}
	if !s.reviewInvitationDispatchReady(ctx) || ctx.Err() != nil {
		return 0, nil
	}
	if err = tx.Commit(ctx); err != nil {
		return 0, errTriageStorage
	}
	return attempt, nil
}

// RunReviewInvitations uses its own pass and timeout so failures in either
// mail workflow cannot delay the other.
func (s *Foundation) RunReviewInvitations(ctx context.Context, every time.Duration, address string,
	send func(context.Context, string, string, string, string) error) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		run, cancel := context.WithTimeout(ctx, 2*time.Minute)
		if err := s.SendQueuedReviewInvitations(run, address, send); err != nil {
			log.Printf("portal: %v", err)
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

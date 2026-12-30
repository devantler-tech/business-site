package identity

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// A reviewer sees one untrusted request and the accepted scope. The token
// binds that snapshot to the reader. It is never a lease or an approval.
func (s *Foundation) workReviewReady(ctx context.Context) bool {
	return s.workQueueReady(ctx) && s.acceptanceReady(ctx) && s.workClassReady(ctx, workFeature)
}

func (s *Foundation) reviewTransaction(ctx context.Context, p Principal, check workCheck, run func(context.Context, pgx.Tx, string) error) error {
	ctx, cancel, call, err := s.beginWork(ctx, p, check)
	if err != nil {
		return err
	}
	defer cancel()
	if check == nil || !s.workReviewReady(ctx) {
		return ErrDenied
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errTriageStorage
	}
	defer rollbackProposalWrite(ctx, tx)
	suggestions := s.suggestionsReady(ctx)
	applications := suggestions && s.applicationChoices(ctx)
	if applications {
		if _, err := tx.Exec(ctx, "SET LOCAL portal.application_suggestions = 'on'"); err != nil {
			return errTriageStorage
		}
	}
	if suggestions {
		if _, err := tx.Exec(ctx, "SET LOCAL portal.suggestions = 'on'"); err != nil {
			return errTriageStorage
		}
	}
	if err := run(ctx, tx, call.worker); err != nil {
		return err
	}
	return s.commitWorkChecked(ctx, p, tx, func(ctx context.Context) bool {
		return s.workReviewReady(ctx) && (!suggestions || s.suggestionsReady(ctx)) && (!applications || s.applicationChoices(ctx))
	}, time.Time{}, func(ctx context.Context) error { return check(ctx, tx) })
}

func (s *Foundation) nextWorkReview(ctx context.Context, p Principal, check workCheck) (*workReviewBrief, error) {
	var item workReviewBrief
	err := s.reviewTransaction(ctx, p, check, func(ctx context.Context, tx pgx.Tx, actor string) error {
		err := tx.QueryRow(ctx, `SELECT token,language,title,brief,scope,deliverables FROM public.portal_next_work_review($1)`, actor).
			Scan(&item.Token, &item.Language, &item.CustomerTitle, &item.CustomerBrief, &item.Scope, &item.Deliverables)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return errTriageStorage
		}
		return nil
	})
	if err != nil || item.Token == "" {
		return nil, err
	}
	return &item, nil
}

func (s *Foundation) recordWorkReview(ctx context.Context, p Principal, v workReviewVerdict, check workCheck) error {
	if !v.valid() {
		return errOperatorInput
	}
	return s.reviewTransaction(ctx, p, check, func(ctx context.Context, tx pgx.Tx, actor string) error {
		var word string
		err := tx.QueryRow(ctx, `SELECT public.portal_record_work_review($1,$2,$3,NULLIF($4,''),$5,$6)`,
			actor, v.Token, v.Class, v.Reason, v.Explanation, secret()).Scan(&word)
		if err != nil {
			return errTriageStorage
		}
		return workOutcome(word)
	})
}

// A delivered project may still have hosting. Reuse its exact offer,
// membership, funding and confirmation readers without reopening the build.
// Roll back a passed-over item's locks before inspecting the next project.
func (s *Foundation) inspectReport(ctx context.Context, tx pgx.Tx, request, client string, keep bool) (bool, error) {
	var project, order, acceptance string
	var typed bool
	err := tx.QueryRow(ctx, `SELECT o.request_id,o.id,o.acceptance_id,o.service_content_format IS NOT NULL
 FROM portal_requests f JOIN portal_orders o ON (o.id,o.client_id)=(f.project_order_id,f.client_id)
 WHERE (f.id,f.client_id)=($1,$2)`, request, client).Scan(&project, &order, &acceptance, &typed)
	if err != nil {
		return false, errTriageStorage
	}
	if !typed {
		return true, nil
	} // only the existing manual Pace release can serve this
	if !s.workReviewReady(ctx) {
		return false, nil
	}
	inspection, err := tx.Begin(ctx)
	if err != nil {
		return false, errTriageStorage
	}
	valid, err := s.reportEvidence(ctx, inspection, project, client, order, acceptance)
	if err != nil {
		return false, err
	}
	finish := inspection.Rollback
	if valid && keep {
		finish = inspection.Commit
	}
	if finish(ctx) != nil {
		return false, errTriageStorage
	}
	return valid, nil
}

func (s *Foundation) reportEvidence(ctx context.Context, tx pgx.Tx, project, client, order, acceptance string) (bool, error) {
	if err := lockProposalRequest(ctx, tx, project); err != nil {
		return false, err
	}
	review, accepted, err := currentProposalAcceptance(ctx, tx, project, client)
	if errors.Is(err, errProposalConflict) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if accepted != acceptance {
		return false, nil
	}
	actor, err := readSharedServiceActor(ctx, tx, project, client, review.Proposal.Version, review.Event, review.Hash)
	if errors.Is(err, errProposalConflict) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !s.projectApprover().sharedProject(actor) {
		return false, nil
	}
	evidence, _, _, err := collectAcceptedWorkEvidence(ctx, tx, project, client, actor, actor, review, accepted)
	if errors.Is(err, errProposalConflict) || errors.Is(err, ErrDenied) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if evidence.Order.Collection != "internal" {
		if err := evidence.checkProjectPrice(ctx, tx); err != nil {
			if errors.Is(err, errProposalConflict) {
				return false, nil
			}
			return false, err
		}
	}
	if evidence.Order.ID != order {
		return false, nil
	}
	proof, err := readOriginalConfirmation(ctx, tx, project, client, accepted, order)
	return proof.State == confirmationSenderAccepted, err
}

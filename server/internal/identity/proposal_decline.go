package identity

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

func (s *Foundation) declineProposal(ctx context.Context, p Principal, id, key, reason string, check workResponseCheck) error {
	tx, client, viewer, err := s.beginClientServiceRequest(ctx, p, id, s.acceptanceReady)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	if err := requireWorkViewer(ctx, tx, viewer); err != nil {
		return err
	}
	var incarnation string
	err = tx.QueryRow(ctx, `SELECT client_incarnation::text FROM portal_proposal_declines
 WHERE request_id=$1 AND client_id=$2 AND context_key=$3`, id, client, key).Scan(&incarnation)
	switch {
	case err == nil && incarnation == viewer.Incarnation:
		return s.finishProposalResponse(ctx, p, tx, s.acceptanceReady, time.Time{}, client, check)
	case err == nil:
		return errProposalConflict
	case !errors.Is(err, pgx.ErrNoRows):
		return errTriageStorage
	}

	review, err := readDecisionReview(ctx, tx, p, id, client, key)
	if err != nil {
		return err
	}
	ready := s.acceptanceReady
	if reason != "" {
		if s.proposalDeclineFeedbackReady(ctx) {
			ready = func(ctx context.Context) bool {
				return s.acceptanceReady(ctx) && s.proposalDeclineFeedbackReady(ctx)
			}
		} else {
			reason = ""
		}
	}
	tag, err := tx.Exec(ctx, `INSERT INTO portal_proposal_declines(request_id,client_id,proposal_version,visibility_event,content_hash,context_key,client_incarnation,reason)
 SELECT $1,$2,$3,$4,$5,$6,$7::uuid,NULLIF($8,'')
 WHERE NOT EXISTS (SELECT 1 FROM portal_proposal_acceptances WHERE request_id=$1 AND client_id=$2 AND proposal_version=$3)`,
		id, client, review.Proposal.Version, review.Event, review.Hash, key, viewer.Incarnation, reason)
	if err != nil {
		return errTriageStorage
	}
	if tag.RowsAffected() != 1 {
		return errProposalConflict
	}
	return s.finishProposalResponse(ctx, p, tx, ready, review.Expires, client, check)
}

func (b *browser) confirmProposalDecline(w http.ResponseWriter, r *http.Request) {
	ctx, cancel, decision, ok := b.beginProposalDecision(w, r, b.declineError, "reason")
	defer cancel()
	if !ok {
		return
	}
	reason := r.PostForm.Get("reason")
	if !validProposalDeclineReason(reason) {
		b.declineError(w, r, http.StatusBadRequest)
		return
	}
	err := b.foundation.declineProposal(ctx, decision.principal, r.PathValue("id"), decision.key, reason, decision.check)
	b.decisionResult(w, r, err, func() { b.declineError(w, r, http.StatusConflict) })
}

func (b *browser) declineError(w http.ResponseWriter, r *http.Request, status int) {
	b.renderRequests(w, r, status, "decline-conflict", projectRequest{ID: r.PathValue("id")}, nil, "")
}

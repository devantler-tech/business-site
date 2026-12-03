package identity

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

func (s *Foundation) declineProposal(ctx context.Context, p Principal, id, key string, check workResponseCheck) error {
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

	var saved proposalReview
	err = tx.QueryRow(ctx, `SELECT content_hash,visibility_event,proposal_version,expires_at FROM portal_proposal_reviews
 WHERE request_id=$1 AND client_id=$2 AND client_issuer=$3 AND client_subject=$4 AND context_key=$5`, id, client, p.issuer, p.subject, key).
		Scan(&saved.Hash, &saved.Event, &saved.Proposal.Version, &saved.Expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return errProposalConflict
	}
	if err != nil {
		return errTriageStorage
	}
	review, err := currentProposalReview(ctx, tx, id, client)
	if err != nil {
		return err
	}
	if !time.Now().Before(saved.Expires) || saved.Hash != review.Hash || saved.Event != review.Event || saved.Proposal.Version != review.Proposal.Version || review.Declined {
		return errProposalConflict
	}
	tag, err := tx.Exec(ctx, `INSERT INTO portal_proposal_declines(request_id,client_id,proposal_version,visibility_event,content_hash,context_key,client_incarnation)
 SELECT $1,$2,$3,$4,$5,$6,$7::uuid
 WHERE NOT EXISTS (SELECT 1 FROM portal_proposal_acceptances WHERE request_id=$1 AND client_id=$2 AND proposal_version=$3)`,
		id, client, saved.Proposal.Version, saved.Event, saved.Hash, key, viewer.Incarnation)
	if err != nil {
		return errTriageStorage
	}
	if tag.RowsAffected() != 1 {
		return errProposalConflict
	}
	return s.finishProposalResponse(ctx, p, tx, s.acceptanceReady, saved.Expires, client, check)
}

func (b *browser) confirmProposalDecline(w http.ResponseWriter, r *http.Request) {
	ctx, cancel, p, check, ok := b.beginDecision(w, r, b.foundation.acceptanceReady)
	defer cancel()
	if !ok {
		return
	}
	key, valid := parseAcceptanceForm(r, true)
	if !valid {
		b.declineError(w, r, http.StatusBadRequest)
		return
	}
	err := b.foundation.declineProposal(ctx, p, r.PathValue("id"), key, check)
	b.decisionResult(w, r, err, func() { b.declineError(w, r, http.StatusConflict) })
}

func (b *browser) declineError(w http.ResponseWriter, r *http.Request, status int) {
	b.renderRequests(w, r, status, "decline-conflict", projectRequest{ID: r.PathValue("id")}, nil, "")
}

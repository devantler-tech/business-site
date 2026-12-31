package identity

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

type proposalDeclineReceipt struct {
	ProposalVersion int       `json:"proposal_version"`
	RecordedAt      time.Time `json:"recorded_at"`
	Reason          string    `json:"reason,omitempty"`
}

// readProposalDeclineReceipt binds the decline to the original member of this
// workspace. Reinstating an account does not recover its old incarnation.
func (s *Foundation) readProposalDeclineReceipt(ctx context.Context, p Principal, client, request string, version int) (proposalDeclineReceipt, error) {
	var receipt proposalDeclineReceipt
	err := s.pool.QueryRow(ctx, `SELECT d.proposal_version,d.recorded_at,COALESCE(d.reason,'')
 FROM portal_proposal_declines d JOIN portal_memberships m ON (m.client_id,m.incarnation)=(d.client_id,d.client_incarnation)
 WHERE d.request_id=$1 AND d.client_id=$2 AND d.proposal_version=$3
   AND m.issuer=$4 AND m.subject=$5 AND m.incarnation::text=$6 AND m.role='client' AND NOT m.revoked`,
		request, client, version, p.issuer, p.subject, p.membershipIncarnation).
		Scan(&receipt.ProposalVersion, &receipt.RecordedAt, &receipt.Reason)
	if errors.Is(err, pgx.ErrNoRows) {
		return proposalDeclineReceipt{}, nil
	}
	if err != nil {
		return proposalDeclineReceipt{}, errTriageStorage
	}
	return receipt, nil
}

func (b *browser) downloadProposalDecline(w http.ResponseWriter, r *http.Request) {
	ctx, cancel, snapshot, current := b.captureWorkResponse(r)
	defer cancel()
	if !current || b.agentView {
		b.triageError(w, r, ErrDenied)
		return
	}
	id := r.PathValue("id")
	version, valid := proposalNumber(r.PathValue("version"), 50)
	if !valid || version == 0 || !opaqueRequestID.MatchString(id) || !b.foundation.acceptanceReady(ctx) {
		http.NotFound(w, r)
		return
	}
	p := snapshot.original.principal
	client, err := b.foundation.requestClient(ctx, p)
	if err != nil {
		b.triageError(w, r, err)
		return
	}
	receipt, err := b.foundation.readProposalDeclineReceipt(ctx, p, client, id, version)
	if err != nil {
		b.triageError(w, r, err)
		return
	}
	receipt.RecordedAt = receipt.RecordedAt.UTC()
	body, err := json.Marshal(receipt)
	if err != nil {
		b.triageError(w, r, errTriageStorage)
		return
	}
	if !b.foundation.acceptanceReady(ctx) || !b.durableSnapshotAllowed(ctx, snapshot, client, "client", b.foundation.pool) {
		b.triageError(w, r, ErrDenied)
		return
	}
	if receipt.ProposalVersion == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="devantler-tech-proposal-decline.json"`)
	_, _ = w.Write(body)
}

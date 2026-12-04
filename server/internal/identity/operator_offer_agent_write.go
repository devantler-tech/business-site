package identity

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

type agentOfferDraftInput struct {
	Key          string `json:"key"`
	Revision     *int   `json:"revision"`
	Scope        string `json:"scope"`
	Deliverables string `json:"deliverables"`
	OneTimeMinor *int64 `json:"oneTimeMinor"`
	MonthlyMinor *int64 `json:"monthlyMinor"`
	OneTimeTerms string `json:"oneTimeTerms"`
	MonthlyTerms string `json:"monthlyTerms"`
}

func (d *agentOfferDraftInput) valid() bool {
	if !opaqueRequestID.MatchString(d.Key) || d.Revision == nil || *d.Revision < 0 ||
		!validAgentDraftPrice(d.OneTimeMinor) || !validAgentDraftPrice(d.MonthlyMinor) {
		return false
	}
	for _, field := range []struct {
		value    *string
		max      int
		optional bool
	}{
		{&d.Scope, 1200, false}, {&d.Deliverables, 1200, false}, {&d.OneTimeTerms, 600, false},
		{&d.MonthlyTerms, 600, *d.MonthlyMinor == 0},
	} {
		*field.value = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(*field.value, "\r\n", "\n"), "\r", "\n"))
		if (!field.optional || *field.value != "") && !validRequestText(*field.value, field.max, true) {
			return false
		}
	}
	return true
}

func validAgentDraftPrice(price *int64) bool {
	return price != nil && *price >= 0 && *price <= 1_000_000_000 && *price%100 == 0
}

func validAgentDraftID(raw string) bool {
	var id pgtype.UUID
	return id.Scan(raw) == nil && id.Valid && id.String() == raw
}

func verifyAgentDraftReference(ctx context.Context, tx pgx.Tx, id, client string, proposal projectProposal) error {
	if proposal.AgentDraftID == "" {
		return nil
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM portal_agent_offer_drafts
 WHERE request_id=$1 AND client_id=$2 AND request_revision=$3 AND review_id=$4::text::uuid)`,
		id, client, proposal.RequestRevision, proposal.AgentDraftID).Scan(&exists); err != nil {
		return errTriageStorage
	}
	if !exists {
		return errProposalConflict
	}
	return nil
}

// Store an agent suggestion for human review. Saving has no effect on a current
// offer or the customer's ability to revise, decline, accept, or pay for it.
func (b *browser) saveAgentOfferDraft(ctx context.Context, r *http.Request) (any, error) {
	var input agentOfferDraftInput
	bound, _ := ctx.Value(operatorAuthorityKey{}).(*operatorAuthority)
	id := r.PathValue("id")
	if bound == nil || bound.kind != "agent" || bound.current == nil || !opaqueRequestID.MatchString(id) || !b.foundation.proposalsReady(ctx) ||
		decodeOperatorInput(r, &input, nil) != nil || !input.valid() {
		return nil, errOperatorInput
	}
	tx, err := b.foundation.pool.Begin(ctx)
	if err != nil {
		return nil, errTriageStorage
	}
	defer rollbackProposalWrite(ctx, tx)
	if err := lockProposalRequest(ctx, tx, id); err != nil {
		return nil, err
	}
	ready := func(ctx context.Context) bool {
		return b.foundation.proposalsReady(ctx) && bound.current(ctx, tx)
	}
	if !ready(ctx) {
		return nil, ErrDenied
	}
	brief, client, err := loadOfferDraftBrief(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	setOperatorTarget(ctx, id)
	if err := appendAgentOfferDraft(ctx, tx, id, client, bound.principal, brief.Revision, input); err != nil {
		return nil, err
	}
	if err := commitProposalWrite(ctx, bound.principal, tx, ready); err != nil {
		return nil, err
	}
	return struct {
		Key      string `json:"key"`
		Revision int    `json:"revision"`
	}{input.Key, *input.Revision}, nil
}

func appendAgentOfferDraft(ctx context.Context, tx pgx.Tx, id, client string, actor Principal, currentRevision int, input agentOfferDraftInput) error {
	payload, err := json.Marshal(input)
	if err != nil {
		return errTriageStorage
	}
	var same bool
	err = tx.QueryRow(ctx, `SELECT payload=$6::jsonb FROM portal_agent_offer_drafts
 WHERE request_id=$1 AND client_id=$2 AND actor_issuer=$3 AND actor_subject=$4 AND submission_key=$5`,
		id, client, actor.issuer, actor.subject, input.Key, payload).Scan(&same)
	switch {
	case err == nil && same:
		return nil
	case err == nil:
		return errOperatorInput
	case !errors.Is(err, pgx.ErrNoRows):
		return errTriageStorage
	}
	if currentRevision != *input.Revision {
		return errOperatorInput
	}
	inserted, err := tx.Exec(ctx, `INSERT INTO portal_agent_offer_drafts
 (request_id,client_id,actor_issuer,actor_subject,submission_key,request_revision,payload)
 SELECT $1,$2,$3,$4,$5,$6,$7 WHERE (SELECT count(*) FROM portal_agent_offer_drafts
 WHERE request_id=$1 AND client_id=$2 AND request_revision=$6)<10`,
		id, client, actor.issuer, actor.subject, input.Key, *input.Revision, payload)
	if err != nil {
		return errTriageStorage
	}
	if inserted.RowsAffected() != 1 {
		return errOperatorInput
	}
	return nil
}

func (s *Foundation) latestAgentOfferDraft(ctx context.Context, operator Principal, id string, revision int) (*projectProposal, error) {
	if err := s.proposalOperator(ctx, operator); err != nil {
		return nil, err
	}
	var draft agentOfferDraftInput
	var reviewID string
	err := s.pool.QueryRow(ctx, `SELECT d.payload,d.review_id::text FROM portal_requests q `+requestLatestRevision+`
 JOIN portal_agent_offer_drafts d ON (d.request_id,d.client_id)=(q.id,q.client_id) AND d.request_revision=COALESCE(r.revision,0)
 WHERE q.id=$1 AND d.request_revision=$2 AND q.project_order_id IS NULL
 AND NOT EXISTS (SELECT 1 FROM portal_request_closures a WHERE (a.request_id,a.client_id)=(q.id,q.client_id))
 AND NOT EXISTS (SELECT 1 FROM portal_proposal_acceptances a WHERE (a.request_id,a.client_id)=(q.id,q.client_id))
 AND EXISTS (SELECT 1 FROM portal_memberships m WHERE m.issuer=$3 AND m.subject=$4
   AND m.role='operator' AND NOT m.revoked AND ($5='' OR m.incarnation::text=$5))
 ORDER BY d.created_at DESC,d.actor_issuer,d.actor_subject,d.submission_key LIMIT 1`,
		id, revision, operator.issuer, operator.subject, operator.membershipIncarnation).Scan(&draft, &reviewID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil || !draft.valid() || *draft.Revision != revision {
		return nil, errTriageStorage
	}
	if err := s.proposalOperator(ctx, operator); err != nil {
		return nil, err
	}
	return &projectProposal{
		Scope: draft.Scope, Deliverables: draft.Deliverables, Currency: "DKK", AgentDraftID: reviewID,
		OneTimeMinor: *draft.OneTimeMinor, MonthlyMinor: *draft.MonthlyMinor,
		OneTimeTerms: draft.OneTimeTerms, MonthlyTerms: draft.MonthlyTerms, RequestRevision: revision,
	}, nil
}

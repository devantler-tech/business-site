package identity

import (
	"context"
	"net/http"
)

type agentOfferFeedbackRow struct {
	Key                   string    `json:"key"`
	Revision              int       `json:"revision"`
	OfferVersion          int       `json:"offerVersion"`
	SuggestedOneTimeMinor int64     `json:"suggestedOneTimeMinor"`
	SuggestedMonthlyMinor int64     `json:"suggestedMonthlyMinor"`
	ReviewedOneTimeMinor  int64     `json:"reviewedOneTimeMinor"`
	ReviewedMonthlyMinor  int64     `json:"reviewedMonthlyMinor"`
	Decision              string    `json:"decision"`
	Publication           string    `json:"publication,omitempty"`
	EditedFields          *[]string `json:"editedFields,omitempty"`
}

// Feedback includes the exact offer versions based on this machine's own
// suggestions. It omits brief text, customer identity and payment effects.
func (b *browser) readAgentOfferFeedback(ctx context.Context, r *http.Request) (any, error) {
	bound, _ := ctx.Value(operatorAuthorityKey{}).(*operatorAuthority)
	id := r.PathValue("id")
	if bound == nil || bound.kind != "agent" || !opaqueRequestID.MatchString(id) {
		return nil, errOperatorInput
	}
	query := r.URL.Query()
	includePublication, validPublication := offerFeedbackFlag(query["includePublication"])
	includeEditedFields, validEditedFields := offerFeedbackFlag(query["includeEditedFields"])
	if !validPublication || !validEditedFields {
		return nil, errOperatorInput
	}
	rows, err := b.foundation.pool.Query(ctx, `SELECT d.submission_key,d.request_revision,p.version,
 (d.payload->>'oneTimeMinor')::bigint,(d.payload->>'monthlyMinor')::bigint,p.one_time_minor,p.monthly_minor,
 CASE WHEN a.proposal_version IS NOT NULL THEN 'accepted'
      WHEN n.proposal_version IS NOT NULL THEN 'declined' ELSE 'reviewed' END,
 CASE WHEN $4::boolean THEN COALESCE((
   SELECT CASE WHEN v.action='withdraw' THEN 'withdrawn'
               WHEN EXISTS (SELECT 1 FROM portal_proposal_visibility later
                WHERE (later.request_id,later.client_id)=(v.request_id,v.client_id) AND later.event>v.event)
               THEN 'superseded' ELSE 'shared' END
   FROM portal_proposal_visibility v
   WHERE (v.request_id,v.client_id,v.proposal_version)=(p.request_id,p.client_id,p.version)
   ORDER BY v.event DESC LIMIT 1
 ),'private') ELSE '' END,
 CASE WHEN $5::boolean THEN array_remove(ARRAY[
   CASE WHEN p.scope IS DISTINCT FROM d.payload->>'scope' THEN 'scope' END,
   CASE WHEN p.deliverables IS DISTINCT FROM d.payload->>'deliverables' THEN 'deliverables' END,
   CASE WHEN p.one_time_terms IS DISTINCT FROM d.payload->>'oneTimeTerms' THEN 'oneTimeTerms' END,
   CASE WHEN p.monthly_terms IS DISTINCT FROM d.payload->>'monthlyTerms' THEN 'monthlyTerms' END
 ]::text[],NULL) END
 FROM portal_agent_offer_drafts d JOIN portal_proposals p
 ON (p.request_id,p.client_id,p.request_revision,p.agent_draft_id)=(d.request_id,d.client_id,d.request_revision,d.review_id)
 LEFT JOIN portal_proposal_acceptances a ON (a.request_id,a.client_id,a.proposal_version)=(p.request_id,p.client_id,p.version)
 LEFT JOIN portal_proposal_declines n ON (n.request_id,n.client_id,n.proposal_version)=(p.request_id,p.client_id,p.version)
 WHERE d.request_id=$1 AND d.actor_issuer=$2 AND d.actor_subject=$3 ORDER BY p.version DESC LIMIT 20`,
		id, bound.principal.issuer, bound.principal.subject, includePublication, includeEditedFields)
	if err != nil {
		return nil, errTriageStorage
	}
	defer rows.Close()
	result := make([]agentOfferFeedbackRow, 0)
	for rows.Next() {
		var row agentOfferFeedbackRow
		var editedFields []string
		if err := rows.Scan(&row.Key, &row.Revision, &row.OfferVersion, &row.SuggestedOneTimeMinor, &row.SuggestedMonthlyMinor,
			&row.ReviewedOneTimeMinor, &row.ReviewedMonthlyMinor, &row.Decision, &row.Publication, &editedFields); err != nil {
			return nil, errTriageStorage
		}
		if includeEditedFields {
			row.EditedFields = &editedFields
		}
		result = append(result, row)
	}
	if rows.Err() != nil {
		return nil, errTriageStorage
	}
	setOperatorTarget(ctx, id)
	return result, nil
}

func offerFeedbackFlag(values []string) (enabled, valid bool) {
	switch len(values) {
	case 0:
		return false, true
	case 1:
		return values[0] == "true", values[0] == "true" || values[0] == "false"
	}
	return false, false
}

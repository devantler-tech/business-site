package identity

import (
	"context"
	"fmt"
)

type requestStage string

func (s requestStage) forRevision(revision int) requestStage {
	if s == "request-received" && revision > 0 {
		return "request-updated"
	}
	return s
}

func (s requestStage) Label(lang string) string {
	var en, da string
	switch s {
	case "request-cancelled":
		en, da = "Request cancelled", "Forespørgsel annulleret"
	case "request-closed":
		en, da = "Request closed", "Forespørgsel afsluttet"
	case "request-updated":
		en, da = "Request updated", "Forespørgsel ændret"
	case "feature-received":
		en, da = "Feature request received", "Ændringsønske modtaget"
	case "feature-finished":
		en, da = "Feature request finished", "Ændringsønske afsluttet"
	case "order-withdrawn":
		en, da = "Order withdrawn", "Fortrydelse registreret"
	case "order-recorded":
		en, da = "Order recorded", "Bestilling registreret"
	case "proposal-accepted":
		en, da = "Proposal accepted", "Tilbud accepteret"
	case "proposal-declined":
		en, da = "Offer declined", "Tilbud afvist"
	case "proposal-withdrawn":
		en, da = "Offer withdrawn", "Tilbud trukket tilbage"
	case "proposal-ready":
		en, da = "Proposal ready for review", "Tilbud klar til gennemgang"
	case "proposal-unavailable":
		en, da = "Offer unavailable for review", "Tilbud kan ikke gennemgås"
	default:
		en, da = "Request received", "Forespørgsel modtaget"
	}
	if lang == "da" {
		return da
	}
	return en
}

func requestStageCase(acceptanceEnabled string) string {
	const newerDraft = `EXISTS(SELECT 1 FROM portal_proposals p
  WHERE (p.request_id,p.client_id)=(q.id,q.client_id) AND p.version>v.proposal_version)`
	// A replacement draft pauses decisions on the previously shared offer.
	// It does not disclose the draft or record a withdrawal.
	return `CASE
 WHEN c.client_subject IS NOT NULL THEN 'request-cancelled'
 WHEN w.order_id IS NOT NULL THEN 'order-withdrawn'
 WHEN o.id IS NOT NULL THEN 'order-recorded'
 WHEN c.request_id IS NOT NULL AND q.project_order_id IS NOT NULL THEN 'feature-finished'
 WHEN c.request_id IS NOT NULL THEN 'request-closed'
 WHEN q.project_order_id IS NOT NULL THEN 'feature-received'
 WHEN v.action='share' AND ` + acceptanceEnabled + ` AND NOT ` + newerDraft + `
  AND EXISTS(SELECT 1 FROM portal_proposal_acceptances a
  WHERE (a.request_id,a.client_id,a.visibility_event,a.proposal_version)=(q.id,q.client_id,v.event,v.proposal_version))
  THEN 'proposal-accepted'
 WHEN v.action='share' AND ` + acceptanceEnabled + ` AND EXISTS(SELECT 1 FROM portal_proposal_declines d
  WHERE (d.request_id,d.client_id,d.proposal_version)=(q.id,q.client_id,v.proposal_version))
  THEN 'proposal-declined'
 WHEN v.action='share' AND ` + acceptanceEnabled + ` AND ` + newerDraft + `
  THEN 'proposal-unavailable'
 WHEN v.action='share' THEN 'proposal-ready'
 WHEN v.action='withdraw' THEN 'proposal-withdrawn'
 ELSE 'request-received' END`
}

func requestStageJoins(billingEnabled, sharingEnabled string) string {
	return ` LEFT JOIN portal_request_closures c ON (c.request_id,c.client_id)=(q.id,q.client_id)
 LEFT JOIN portal_orders o ON ` + billingEnabled + ` AND (o.request_id,o.client_id)=(q.id,q.client_id)
 LEFT JOIN portal_order_withdrawals w ON w.order_id=o.id
 LEFT JOIN LATERAL (SELECT action,event,proposal_version FROM portal_proposal_visibility
  WHERE ` + sharingEnabled + ` AND (request_id,client_id)=(q.id,q.client_id) ORDER BY event DESC LIMIT 1) v ON true`
}

// readRequestStages exposes only the customer-visible stage of the
// already selected requests. Its caller owns the final session checkpoint.
func (s *Foundation) readRequestStages(ctx context.Context, client string, requests []projectRequest) (map[string]requestStage, error) {
	sharing := s.sharingReady(ctx)
	acceptance := sharing && s.acceptanceReady(ctx)
	billing := acceptance && s.orderReady(ctx)
	ids := make([]string, 0, len(requests))
	for _, d := range requests {
		ids = append(ids, d.ID)
	}
	rows, err := s.pool.Query(ctx, `SELECT q.id,`+requestStageCase("$5")+` FROM portal_requests q`+
		requestStageJoins("$3", "$4")+` WHERE q.client_id=$1 AND q.id=ANY($2)`, client, ids, billing, sharing, acceptance)
	if err != nil {
		return nil, fmt.Errorf("read request list stages: %w", err)
	}
	defer rows.Close()
	stages := make(map[string]requestStage, len(requests))
	for rows.Next() {
		var id string
		var stage requestStage
		if err := rows.Scan(&id, &stage); err != nil {
			return nil, fmt.Errorf("decode request list stage: %w", err)
		}
		stages[id] = stage
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read request list stages: %w", err)
	}
	if len(stages) != len(requests) || sharing && !s.sharingReady(ctx) ||
		acceptance && !s.acceptanceReady(ctx) || billing && !s.orderReady(ctx) || !s.requestsReady(ctx) {
		return nil, ErrDenied
	}
	return stages, nil
}

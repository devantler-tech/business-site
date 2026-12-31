package identity

import (
	"context"
	"fmt"
)

type requestStage string

// forRequest says more about a request that nobody has answered yet: the customer
// changed it, or Devantler Tech started it for them.
func (s requestStage) forRequest(d projectRequest) requestStage {
	switch {
	case s != "request-received":
		return s
	case d.Revision > 0:
		return "request-updated"
	case d.StartedByOperator:
		return "project-started"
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
	case "project-started":
		en, da = "Proposal on its way", "Tilbud på vej"
	case "feature-received":
		en, da = "Feature request received", "Ændringsønske modtaget"
	case "order-withdrawn":
		en, da = "Order withdrawn", "Fortrydelse registreret"
	case "order-completed":
		en, da = "Delivered", "Leveret"
	case "order-hosted":
		en, da = "Delivered, hosting runs", "Leveret, hosting kører"
	case "order-recorded":
		en, da = "Order recorded", "Bestilling registreret"
	case "delivery-waiting", "question-waiting":
		return progressAwaitInput.Label(lang)
	case "proposal-accepted":
		en, da = "Proposal accepted", "Tilbud accepteret"
	case "proposal-declined":
		en, da = "Proposal declined", "Tilbud afvist"
	case "proposal-withdrawn":
		en, da = "Proposal withdrawn", "Tilbud trukket tilbage"
	case "proposal-ready":
		en, da = "Proposal ready for review", "Tilbud klar til gennemgang"
	default:
		en, da = "Request received", "Forespørgsel modtaget"
	}
	if lang == "da" {
		return da
	}
	return en
}

func hostingForRequest(progress bool) string {
	hosted := currentlyBilling
	if progress {
		hosted += " OR EXISTS (WITH " + continuingHosting + " SELECT 1 FROM running WHERE order_id=o.id)"
	}
	return hosted
}

func requestStageCase(acceptanceEnabled string, progress bool) string {
	delivered := "EXISTS(SELECT 1 FROM portal_order_completions x WHERE x.order_id=o.id)"
	if progress {
		delivered += " OR EXISTS(SELECT 1 FROM portal_project_handoffs h WHERE (h.request_id,h.client_id)=(q.id,q.client_id) AND h.outcome='complete')"
	}
	return `CASE
 WHEN c.client_subject IS NOT NULL THEN 'request-cancelled'
 WHEN w.order_id IS NOT NULL THEN 'order-withdrawn'
 WHEN o.id IS NOT NULL AND (` + delivered + `) THEN CASE WHEN ` + hostingForRequest(progress) + ` THEN 'order-hosted' ELSE 'order-completed' END
 WHEN o.id IS NOT NULL THEN 'order-recorded'
 WHEN c.request_id IS NOT NULL THEN 'request-closed'
 WHEN q.project_order_id IS NOT NULL THEN 'feature-received'
 WHEN v.action='share' AND ` + acceptanceEnabled + ` AND EXISTS(SELECT 1 FROM portal_proposal_acceptances a
  WHERE (a.request_id,a.client_id,a.visibility_event,a.proposal_version)=(q.id,q.client_id,v.event,v.proposal_version))
  THEN 'proposal-accepted'
 WHEN v.action='share' AND ` + acceptanceEnabled + ` AND EXISTS(SELECT 1 FROM portal_proposal_declines d
  WHERE (d.request_id,d.client_id,d.proposal_version)=(q.id,q.client_id,v.proposal_version))
  THEN 'proposal-declined'
 WHEN v.action='share' THEN 'proposal-ready'
 WHEN v.action='withdraw' THEN 'proposal-withdrawn'
 ELSE 'request-received' END`
}

func requestStageJoins(billingEnabled, sharingEnabled string, delivery bool) string {
	return ` LEFT JOIN ` + requestClosures(delivery, false) + ` c ON (c.request_id,c.client_id)=(q.id,q.client_id)
 LEFT JOIN portal_orders o ON ` + billingEnabled + ` AND (o.request_id,o.client_id)=(q.id,q.client_id)
 LEFT JOIN portal_order_withdrawals w ON w.order_id=o.id
 LEFT JOIN LATERAL (
  SELECT vis.action,vis.event,vis.proposal_version,p.request_revision
  FROM portal_proposal_visibility vis
  JOIN portal_proposals p ON (p.request_id,p.client_id,p.version)=(vis.request_id,vis.client_id,vis.proposal_version)
  WHERE ` + sharingEnabled + ` AND (vis.request_id,vis.client_id)=(q.id,q.client_id)
  ORDER BY vis.event DESC LIMIT 1
 ) v ON v.request_revision=COALESCE(r.revision,0)`
}

const questionWaiting = `EXISTS (
 SELECT 1 FROM public.portal_question_history() h WHERE (h.request_id,h.client_id)=(q.id,q.client_id)
 AND (c.request_id IS NULL OR h.class='maintenance')
 AND h.state='waiting' AND h.reason='' AND h.question<>'')`

const deliveryWaiting = `EXISTS (
 SELECT 1 FROM public.portal_delivery_history() d WHERE (d.request_id,d.client_id)=(q.id,q.client_id)
 AND d.class='project' AND d.reason='' AND d.state='waiting')`

// readRequestStages exposes only the customer-visible stage of the
// already selected requests. Its caller owns the final session checkpoint.
func (s *Foundation) readRequestStages(ctx context.Context, client string, requests []projectRequest) (map[string]requestStage, error) {
	sharing := s.sharingReady(ctx)
	acceptance := sharing && s.acceptanceReady(ctx)
	billing := acceptance && s.orderReady(ctx)
	progress := billing && s.projectProgressReady(ctx)
	delivery := s.deliveryReady(ctx)
	questions := s.questionsReady(ctx)
	ids := make([]string, 0, len(requests))
	for _, d := range requests {
		ids = append(ids, d.ID)
	}
	stage := requestStageCase("$5", progress)
	if questions && progress {
		// Hosted work can continue after an operator closed the original request.
		// Use the same closure rule as the customer question history.
		stage = `CASE WHEN o.id IS NOT NULL AND c.client_subject IS NULL AND w.order_id IS NULL AND ` + questionWaiting + ` THEN 'question-waiting' ELSE ` + stage + ` END`
	}
	if delivery && progress {
		// Home and Projects only need to know whether a reply is due.
		// The receipt reads the actual change and its current event.
		stage = `CASE WHEN o.id IS NOT NULL AND c.request_id IS NULL AND w.order_id IS NULL AND ` + deliveryWaiting + ` THEN 'delivery-waiting' ELSE ` + stage + ` END`
	}
	rows, err := s.pool.Query(ctx, `SELECT q.id,`+stage+` FROM portal_requests q`+
		requestLatestRevision+requestStageJoins("$3", "$4", delivery)+` WHERE q.client_id=$1 AND q.id=ANY($2)`, client, ids, billing, sharing, acceptance)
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
		acceptance && !s.acceptanceReady(ctx) || billing && !s.orderReady(ctx) ||
		progress && !s.projectProgressReady(ctx) || delivery && !s.deliveryReady(ctx) ||
		questions && !s.questionsReady(ctx) || !s.requestsReady(ctx) {
		return nil, ErrDenied
	}
	return stages, nil
}

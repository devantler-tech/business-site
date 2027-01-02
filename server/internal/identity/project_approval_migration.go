package identity

import _ "embed"

//go:embed project-approval.sql
var projectApprovalBinding string

// The first claim records the existing share. A cleared pointer is a stop,
// never a reason to create a fresh approval. These facts only give an item
// its place. The Go reader checks the share, funding and confirmation.
const projectApprovalCandidates = `
  UNION ALL
  SELECT 'project',o.request_id,o.client_id,NULL,'valid',q.submitted_at,v.recorded_at
  FROM public.portal_orders o
  JOIN public.portal_requests q ON (q.id,q.client_id)=(o.request_id,o.client_id)
  JOIN public.portal_proposal_acceptances a
    ON (a.id,a.request_id,a.client_id)=(o.acceptance_id,o.request_id,o.client_id)
  JOIN public.portal_proposal_visibility v
    ON (v.request_id,v.client_id,v.event,v.proposal_version,v.content_hash)=
       (a.request_id,a.client_id,a.visibility_event,a.proposal_version,a.content_hash)
  WHERE 'project'=ANY(served) AND o.collection IN ('invoice','card')
    AND o.service_content_format=2 AND o.appointment_reservation_id IS NULL AND v.action='share' AND v.operator_incarnation IS NOT NULL
    AND NOT EXISTS (SELECT 1 FROM public.portal_work_current c WHERE c.request_id=o.request_id)
    AND EXISTS (SELECT 1 FROM public.portal_order_charges h WHERE h.order_id=o.id AND h.state='settled')`

// Keep the same queue snapshot, lease guards and grants. Only a decision
// backed by the exact share has no deadline. The turn and window still end.
const projectDeadline = "(CASE WHEN a.shared_by IS NULL THEN a.expires_at ELSE 'infinity'::timestamptz END)"

var projectApprovalSchema = projectApprovalBinding +
	paceLeaseRoutine(paceQueueCandidatesSchema, "portal_work_candidates",
		"a.expires_at", projectDeadline, "\n)\nSELECT i.class", projectApprovalCandidates+"\n)\nSELECT i.class") +
	paceLeaseRoutine(paceLeaseSchema, "portal_work_window_end", "a.expires_at", projectDeadline) +
	paceLeaseRoutine(paceLeaseSchema, "portal_validate_work_lease_selection", "a.expires_at", projectDeadline) +
	paceLeaseRoutine(paceLeaseSchema, "portal_validate_work_lease_window", "a.expires_at", projectDeadline) +
	paceLeaseRoutine(paceLeaseSchema, "portal_release_work_checked", "a.expires_at", projectDeadline) +
	paceLeaseRoutine(projectQueueStatusSchema, "portal_project_queue_status", "a.expires_at", projectDeadline)

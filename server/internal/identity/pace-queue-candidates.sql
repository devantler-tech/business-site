-- Keep the queue revision current when a card subscription ends or the
-- company workspace's internal funding grant changes.
CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed
    AFTER INSERT OR UPDATE OR DELETE ON public.portal_card_cancellations
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION public.portal_record_work_queue_revision();

CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed
    AFTER INSERT OR UPDATE OR DELETE ON public.portal_internal_funding_workspaces
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION public.portal_record_work_queue_revision();

-- A sponsor can pay for Pace across its workspace. Work always takes place
-- in the repository of the specific project the feature belongs to.
CREATE FUNCTION public.portal_pace_work_candidate(feature text, workspace text, at_time timestamptz)
RETURNS TABLE(repository text, payment_order text, tier text, period text, first_approval timestamptz)
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
SELECT target.repository, funding.payment_order, funding.tier, funding.period,
  (SELECT min(a.decided_at) FROM public.portal_work_approvals a
    WHERE (a.request_id,a.client_id)=(project.request_id,project.client_id))
FROM public.portal_requests f
JOIN public.portal_orders project ON (project.id,project.client_id)=(f.project_order_id,f.client_id)
CROSS JOIN LATERAL public.portal_pace_funding(f.id,f.client_id,at_time) funding
CROSS JOIN LATERAL (SELECT public.portal_work_repository(project.request_id,project.client_id) AS repository) target
WHERE (f.id,f.client_id)=(feature,workspace)
  AND target.repository IS NOT NULL
  AND public.portal_work_item_open('pace',f.id,f.client_id,NULL) IS TRUE
$$;
REVOKE ALL ON FUNCTION public.portal_pace_work_candidate(text,text,timestamptz) FROM PUBLIC;

-- Return the same opaque candidate facts as the other classes. The worker's
-- class gates remain responsible for which classes it requests.
CREATE OR REPLACE FUNCTION public.portal_work_candidates(served text[])
RETURNS TABLE(class text, request_id text, client_id text, authorization_id text, state text, sent_at timestamptz, approved_at timestamptz,
  resumed_at timestamptz, turn_ended_at timestamptz, observed_at timestamptz, queue_revision bigint, issued_fence bigint)
LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
WITH clock AS MATERIALIZED (SELECT clock_timestamp() AS at),
judged AS MATERIALIZED (
  SELECT clock.at,(SELECT r.revision FROM public.portal_work_queue_revision r WHERE r.singleton) AS revision,
    (SELECT s.issued_fence FROM public.portal_work_lease_slot s WHERE s.singleton AND NOT EXISTS (
      SELECT 1 FROM public.portal_work_leases l WHERE clock.at<coalesce(l.released_at,l.expires_at))) AS fence
  FROM clock
),
items AS (
  SELECT 'project' AS class,q.id AS request_id,q.client_id,NULL::text AS authorization_id,'valid' AS state,q.submitted_at AS sent_at,
    (SELECT min(first.decided_at) FROM public.portal_work_approvals first WHERE (first.request_id,first.client_id)=(q.id,q.client_id)) AS approved_at
  FROM judged CROSS JOIN public.portal_work_current c
  JOIN public.portal_work_approvals a ON (a.id,a.request_id,a.client_id)=(c.approval_id,c.request_id,c.client_id)
  JOIN public.portal_requests q ON (q.id,q.client_id)=(c.request_id,c.client_id)
  WHERE judged.at<a.expires_at AND NOT EXISTS (SELECT 1 FROM public.portal_work_revocations r WHERE r.approval_id=a.id)
  UNION ALL
  SELECT 'maintenance',d.request_id,d.client_id,d.authorization_id::text,
    public.portal_maintenance_authority(d.request_id,d.client_id,d.period_id,d.revision,d.operator_incarnation,judged.at),d.recorded_at,NULL
  FROM judged CROSS JOIN public.portal_maintenance_authorizations d
  WHERE NOT EXISTS (SELECT 1 FROM public.portal_maintenance_revocations v
    WHERE (v.request_id,v.client_id,v.authorization_id)=(d.request_id,d.client_id,d.authorization_id))
  UNION ALL
  SELECT 'pace',f.id,f.client_id,NULL,'valid',f.submitted_at,candidate.first_approval
  FROM judged
  JOIN public.portal_requests f ON 'pace'=ANY(served) AND f.project_order_id IS NOT NULL
  CROSS JOIN LATERAL public.portal_pace_work_candidate(f.id,f.client_id,judged.at) candidate
)
SELECT i.class,i.request_id,i.client_id,i.authorization_id,i.state,i.sent_at,i.approved_at,
  (SELECT max(e.recorded_at) FROM public.portal_work_events e WHERE (e.request_id,e.client_id)=(i.request_id,i.client_id)
    AND e.authorization_id IS NOT DISTINCT FROM i.authorization_id AND e.kind='resumed'),
  (SELECT max(least(coalesce(l.released_at,l.expires_at),judged.at)) FROM public.portal_work_leases l
    WHERE (l.request_id,l.client_id)=(i.request_id,i.client_id) AND l.authorization_id IS NOT DISTINCT FROM i.authorization_id),
  judged.at,judged.revision,judged.fence
FROM judged CROSS JOIN items i
WHERE i.class=ANY(served) AND i.state IS DISTINCT FROM 'absent' AND i.state IS DISTINCT FROM 'paused'
  AND public.portal_work_item_open(i.class,i.request_id,i.client_id,i.authorization_id) IS NOT FALSE
  AND (i.class='pace' OR public.portal_work_repository(i.request_id,i.client_id) IS NOT NULL)
LIMIT 201
$$;

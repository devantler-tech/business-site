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

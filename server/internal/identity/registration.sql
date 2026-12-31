-- Store the two file choices in the same project history. A later manual
-- pause (silence or two changes undone) survives a reread of the same declaration.
ALTER TABLE public.portal_suggestion_events
 ADD COLUMN source_repository text,
 ADD COLUMN source_operator uuid,
 ADD COLUMN source_pace text,
 ADD COLUMN source_minor bigint,
 ADD COLUMN source_automatic boolean,
 ADD CONSTRAINT suggestion_registration CHECK (
   num_nonnulls(source_repository,source_operator,source_pace,source_minor,source_automatic)=0
   OR (num_nonnulls(source_repository,source_operator,source_pace,source_minor,source_automatic)=5
      AND state IN ('enable','disable') AND client_id='devantler-tech' AND member IS NOT NULL
      AND source_repository ~ '^devantler-tech/[a-z0-9][a-z0-9._-]{0,99}$'
      AND (state='disable' OR (source_pace IN ('pace-slow','pace-medium','pace-fast') AND source_minor>0))
      AND (NOT source_automatic OR state='enable')));

-- Only an existing company order with its own registration and current
-- grant can use this time. Never use a customer's payment as a sponsor.
CREATE FUNCTION public.portal_application_budget(item text, judged timestamptz)
RETURNS TABLE(tier text,payer text,period text,price bigint)
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
 SELECT substr(d.source_pace,6),o.id,to_char(month.start,'YYYY-MM'),d.source_minor
 FROM (SELECT * FROM public.portal_suggestion_events e WHERE e.project=item AND e.state IN ('enable','disable')
   ORDER BY e.seq DESC LIMIT 1) d
 JOIN public.portal_orders o ON (o.request_id,o.client_id)=(item,d.client_id)
 JOIN public.portal_internal_funding_workspaces g ON g.workspace_id=o.internal_funding_workspace
 JOIN public.portal_memberships m ON (m.incarnation,m.client_id,m.role)=(d.source_operator,d.client_id,'operator') AND NOT m.revoked
 JOIN public.portal_memberships c ON (c.incarnation,c.client_id,c.role)=(d.member,d.client_id,'client') AND NOT c.revoked
 CROSS JOIN LATERAL (SELECT date_trunc('month',judged AT TIME ZONE 'Europe/Copenhagen')::date AS start) month
 WHERE d.state='enable' AND d.client_id='devantler-tech' AND o.collection='internal' AND NOT o.company_test_checkout
 AND g.workspace_id=d.client_id AND o.monthly_minor>0 AND o.monthly_from<=month.start AND o.placed_at<=judged
 AND public.portal_work_repository(item,d.client_id)=d.source_repository
 AND NOT EXISTS (SELECT 1 FROM public.portal_work_targets t WHERE t.repository=d.source_repository AND t.client_id<>d.client_id)
 AND NOT EXISTS (SELECT 1 FROM public.portal_request_revisions r WHERE r.request_id=item)
 AND NOT EXISTS (SELECT 1 FROM public.portal_order_withdrawals w WHERE w.order_id=o.id)
 AND NOT EXISTS (SELECT 1 FROM public.portal_order_ends e WHERE e.order_id=o.id)
 AND NOT EXISTS (SELECT 1 FROM public.portal_earlier_order_ends e WHERE e.order_id=o.id)
 AND NOT EXISTS (SELECT 1 FROM public.portal_workspace_settings s WHERE s.workspace_id=d.client_id AND s.closed_at IS NOT NULL)
 AND NOT EXISTS (SELECT 1 FROM public.portal_project_archives WHERE request_id=item)
 AND NOT EXISTS (SELECT 1 FROM public.portal_workspace_archives WHERE workspace_id=d.client_id)
 AND NOT EXISTS (SELECT 1 FROM public.portal_request_closures x WHERE x.request_id=item)
 AND EXISTS (SELECT 1 FROM public.portal_project_handoffs h WHERE h.request_id=item AND h.ready_event IS NULL AND h.outcome='complete')
$$;
REVOKE ALL ON FUNCTION public.portal_application_budget(text,timestamptz) FROM PUBLIC;

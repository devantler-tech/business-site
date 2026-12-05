-- The browser receives a fixed status and no queue notes or private evidence.
CREATE FUNCTION public.portal_project_queue_status(
    project text, workspace text, viewer_issuer text, viewer_subject text, viewer_incarnation uuid
) RETURNS text
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
    SELECT coalesce((
        SELECT CASE
            WHEN latest.kind = 'finished' THEN ''
            WHEN latest.kind = 'held' AND latest.reason = 'customer' THEN 'awaiting-input'
            WHEN latest.kind = 'held' THEN 'on-hold'
            WHEN latest.kind = 'ready' AND latest.fence IS NOT NULL AND
                 starts_with(latest.reference, 'https://github.com/' || target.repository || '/pull/') THEN 'under-review'
            WHEN latest.kind = 'ready' THEN 'on-hold'
            WHEN EXISTS (
                SELECT 1 FROM public.portal_work_leases l
                WHERE (l.request_id,l.client_id) = (project,workspace) AND l.class = 'project'
                  AND (l.approval_id,l.approval_generation) = (approval.id,approval.generation)
                  AND l.authorization_id IS NULL AND l.repository = target.repository
                  AND l.acquired_at <= statement_timestamp() AND statement_timestamp() < coalesce(l.released_at,l.expires_at)
            ) THEN 'in-progress'
            WHEN o.collection IN ('card','invoice') AND o.one_time_minor > 0 AND EXISTS (
                SELECT 1 FROM public.portal_order_charges c
                WHERE c.order_id = o.id AND c.period = 'acceptance' AND c.state = 'booked'
                  AND c.gross_minor = o.one_time_minor
                  AND NOT EXISTS (SELECT 1 FROM public.portal_charge_reversals v WHERE (v.order_id,v.period) = (c.order_id,c.period))
            ) THEN 'awaiting-payment'
            WHEN latest.kind = 'resumed' OR approval.id IS NOT NULL THEN 'awaiting-start'
            ELSE ''
        END
        FROM public.portal_orders o
        CROSS JOIN LATERAL (SELECT public.portal_work_repository(project,workspace) AS repository) target
        LEFT JOIN LATERAL (
            SELECT e.kind, e.reason, e.fence, e.reference FROM public.portal_work_events e
            WHERE (e.request_id,e.client_id) = (project,workspace)
              AND e.authorization_id IS NULL AND e.kind IN ('held','ready','resumed','finished')
            ORDER BY e.seq DESC LIMIT 1
        ) latest ON true
        LEFT JOIN LATERAL (
            SELECT a.id, c.generation
            FROM public.portal_work_current c
            JOIN public.portal_work_approvals a ON (a.request_id,a.client_id,a.id) = (c.request_id,c.client_id,c.approval_id)
            WHERE (c.request_id,c.client_id) = (project,workspace) AND a.order_id = o.id
              AND a.expires_at > statement_timestamp()
              AND NOT EXISTS (SELECT 1 FROM public.portal_work_revocations v WHERE v.approval_id = a.id)
              AND NOT EXISTS (SELECT 1 FROM public.portal_charge_reversals v WHERE (v.order_id,v.period) = (a.order_id,a.charge_period))
        ) approval ON true
        WHERE (o.request_id,o.client_id) = (project,workspace)
          AND EXISTS (
              SELECT 1 FROM public.portal_memberships m
              WHERE (m.issuer,m.subject,m.incarnation) = (viewer_issuer,viewer_subject,viewer_incarnation)
                AND NOT m.revoked AND (m.role = 'operator' OR (m.role = 'client' AND m.client_id = workspace))
          )
          AND NOT EXISTS (SELECT 1 FROM public.portal_workspace_settings s WHERE s.workspace_id = workspace AND s.closed_at IS NOT NULL)
          AND NOT EXISTS (SELECT 1 FROM public.portal_request_closures q WHERE (q.request_id,q.client_id) = (project,workspace))
          AND NOT EXISTS (SELECT 1 FROM public.portal_order_withdrawals v WHERE v.order_id = o.id)
          AND NOT EXISTS (SELECT 1 FROM public.portal_order_completions v WHERE v.order_id = o.id)
    ), '')
$$;
REVOKE ALL ON FUNCTION public.portal_project_queue_status(text,text,text,text,uuid) FROM PUBLIC;

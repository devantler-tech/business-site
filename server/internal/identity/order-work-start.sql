-- Only the operator sees the first recorded start for this exact order.
CREATE FUNCTION public.portal_order_work_start(
    order_id text, project text, workspace text, viewer_issuer text, viewer_subject text, viewer_incarnation uuid
) RETURNS timestamptz
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
    SELECT (
        SELECT min(started_at) FROM (
            SELECT l.acquired_at AS started_at
            FROM public.portal_work_leases l
            JOIN public.portal_work_approvals a
              ON (a.id,a.request_id,a.client_id) = (l.approval_id,l.request_id,l.client_id)
            WHERE (l.request_id,l.client_id) = (o.request_id,o.client_id)
              AND l.class = 'project' AND l.turn = l.fence
              AND o.appointment_reservation_id IS NULL
              AND l.approval_generation - 1 = a.expected_generation
              AND a.acceptance_id = o.acceptance_id AND (a.order_id = o.id OR a.order_id IS NULL)
            UNION ALL
            SELECT p.recorded_at FROM public.portal_project_progress p
            WHERE (p.request_id,p.client_id) = (o.request_id,o.client_id) AND p.stage = 'in-progress'
        ) evidence
        WHERE started_at BETWEEN o.placed_at AND statement_timestamp()
    )
    FROM public.portal_orders o
    WHERE (o.id,o.request_id,o.client_id) = (order_id,project,workspace)
      AND isfinite(o.placed_at)
      AND EXISTS (
          SELECT 1 FROM public.portal_memberships m
          WHERE (m.issuer,m.subject,m.incarnation) = (viewer_issuer,viewer_subject,viewer_incarnation)
            AND m.role = 'operator' AND NOT m.revoked
      )
$$;
REVOKE ALL ON FUNCTION public.portal_order_work_start(text,text,text,text,text,uuid) FROM PUBLIC;

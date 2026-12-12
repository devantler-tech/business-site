CREATE FUNCTION public.portal_project_handoff_ready_at(
    project text, workspace text, verified_event bigint,
    viewer_issuer text, viewer_subject text, viewer_incarnation uuid
) RETURNS timestamptz
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
    SELECT e.recorded_at
    FROM public.portal_project_handoffs h
    JOIN public.portal_orders o ON (o.request_id,o.client_id) = (h.request_id,h.client_id)
    JOIN public.portal_work_events e ON (e.seq,e.request_id,e.client_id) = (h.ready_event,h.request_id,h.client_id)
    WHERE (h.request_id,h.client_id,h.finished_event) = (project,workspace,verified_event)
      AND e.kind = 'ready' AND e.authorization_id IS NULL
      AND isfinite(o.placed_at) AND h.verified_at <= statement_timestamp()
      AND e.recorded_at BETWEEN o.placed_at AND h.verified_at
      AND EXISTS (
          SELECT 1 FROM public.portal_memberships m
          WHERE (m.issuer,m.subject,m.incarnation) = (viewer_issuer,viewer_subject,viewer_incarnation)
            AND m.role = 'operator' AND NOT m.revoked
      )
$$;
REVOKE ALL ON FUNCTION public.portal_project_handoff_ready_at(text,text,bigint,text,text,uuid) FROM PUBLIC;

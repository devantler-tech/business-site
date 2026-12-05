CREATE TABLE public.portal_project_handoffs (
    request_id text NOT NULL,
    client_id text NOT NULL,
    ready_event bigint NOT NULL REFERENCES public.portal_work_events(seq) ON DELETE CASCADE,
    finished_event bigint NOT NULL UNIQUE REFERENCES public.portal_work_events(seq) ON DELETE CASCADE,
    outcome text NOT NULL CHECK (outcome IN ('complete', 'partial')),
    verified_at timestamptz NOT NULL,
    PRIMARY KEY (request_id, client_id),
    FOREIGN KEY (request_id, client_id) REFERENCES public.portal_requests(id, client_id) ON DELETE CASCADE,
    CHECK (finished_event > ready_event)
);
REVOKE ALL ON public.portal_project_handoffs FROM PUBLIC;

-- Only the operator sees the private reference from the current ready event.
CREATE FUNCTION public.portal_project_handoff_candidate(
    project text, workspace text, actor_issuer text, actor_subject text, actor_incarnation uuid
) RETURNS TABLE (ready_event bigint, seen_event bigint, reference text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
    SELECT event.seq, public.portal_work_latest_event(project, workspace, NULL), event.reference
    FROM (
        SELECT e.seq, e.kind, e.reference, e.fence
        FROM public.portal_work_events e
        WHERE (e.request_id, e.client_id) = (project, workspace)
          AND e.authorization_id IS NULL AND e.kind IN ('ready', 'held', 'resumed', 'finished')
        ORDER BY e.seq DESC LIMIT 1
    ) event
    WHERE event.kind = 'ready' AND event.fence IS NOT NULL
      AND starts_with(event.reference, 'https://github.com/' || public.portal_work_repository(project, workspace) || '/pull/')
      AND EXISTS (
          SELECT 1 FROM public.portal_memberships m
          WHERE (m.incarnation, m.issuer, m.subject, m.role) = (actor_incarnation, actor_issuer, actor_subject, 'operator')
            AND NOT m.revoked
      )
      AND EXISTS (SELECT 1 FROM public.portal_orders o WHERE (o.request_id, o.client_id) = (project, workspace))
      AND NOT EXISTS (SELECT 1 FROM public.portal_workspace_settings s WHERE s.workspace_id = workspace AND s.closed_at IS NOT NULL)
      AND NOT EXISTS (SELECT 1 FROM public.portal_project_handoffs h WHERE (h.request_id, h.client_id) = (project, workspace))
$$;
REVOKE ALL ON FUNCTION public.portal_project_handoff_candidate(text,text,text,text,uuid) FROM PUBLIC;

CREATE FUNCTION public.portal_confirm_project_handoff(
    project text, workspace text, actor_issuer text, actor_subject text, actor_incarnation uuid,
    expected_ready bigint, expected_seen bigint, event_key text, verified_outcome text
) RETURNS text
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    candidate record;
    saved record;
    result text;
BEGIN
    IF current_setting('transaction_isolation') <> 'read committed'
      OR NOT coalesce(verified_outcome IN ('complete', 'partial'), false)
      OR NOT coalesce(expected_ready > 0 AND expected_seen >= expected_ready, false) THEN
        RETURN 'conflict';
    END IF;
    PERFORM m.incarnation
    FROM public.portal_memberships m
    WHERE m.incarnation = actor_incarnation AND m.issuer = actor_issuer AND m.subject = actor_subject
      AND m.role = 'operator' AND NOT m.revoked
    FOR SHARE OF m;
    IF NOT FOUND THEN RETURN 'denied'; END IF;
    IF NOT EXISTS (SELECT 1 FROM public.portal_requests q WHERE (q.id, q.client_id) = (project, workspace)) THEN
        RETURN 'missing';
    END IF;
    PERFORM public.portal_lock_work_slot(project, workspace, NULL, NULL);

    SELECT h.ready_event, h.outcome, e.submission_key, e.operator_issuer, e.operator_subject INTO saved
    FROM public.portal_project_handoffs h
    JOIN public.portal_work_events e ON e.seq = h.finished_event
    WHERE (h.request_id, h.client_id) = (project, workspace);
    IF FOUND THEN
        RETURN CASE WHEN (saved.ready_event, saved.outcome, saved.submission_key, saved.operator_issuer, saved.operator_subject)
            IS NOT DISTINCT FROM (expected_ready, verified_outcome, event_key, actor_issuer, actor_subject)
          THEN 'recorded' ELSE 'conflict' END;
    END IF;
    SELECT * INTO candidate FROM public.portal_project_handoff_candidate(project, workspace, actor_issuer, actor_subject, actor_incarnation);
    IF NOT FOUND OR (candidate.ready_event, candidate.seen_event) IS DISTINCT FROM (expected_ready, expected_seen)
      OR EXISTS (SELECT 1 FROM public.portal_work_events e WHERE (e.request_id, e.submission_key) = (project, event_key))
      OR (verified_outcome = 'complete' AND EXISTS (
          SELECT 1 FROM public.portal_order_withdrawals v
          JOIN public.portal_orders o ON o.id = v.order_id
          WHERE (o.request_id, o.client_id) = (project, workspace)
      )) THEN
        RETURN 'conflict';
    END IF;
    result := public.portal_record_work_event(project, NULL, actor_issuer, actor_subject, actor_incarnation, expected_seen, event_key, 'finished', NULL, NULL);
    IF result <> 'recorded' THEN RETURN result; END IF;
    INSERT INTO public.portal_project_handoffs(request_id, client_id, ready_event, finished_event, outcome, verified_at)
    SELECT project, workspace, expected_ready, e.seq, verified_outcome, e.recorded_at
    FROM public.portal_work_events e
    WHERE (e.request_id, e.client_id, e.submission_key) = (project, workspace, event_key)
      AND e.kind = 'finished';
    IF NOT FOUND THEN RAISE EXCEPTION 'handoff completion was not recorded'; END IF;
    RETURN 'recorded';
END;
$$;
REVOKE ALL ON FUNCTION public.portal_confirm_project_handoff(text,text,text,text,uuid,bigint,bigint,text,text) FROM PUBLIC;

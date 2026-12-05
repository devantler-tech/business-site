ALTER TABLE public.portal_project_handoffs ALTER COLUMN ready_event DROP NOT NULL;

CREATE FUNCTION public.portal_project_closeout_candidate(
    project text, workspace text, actor_issuer text, actor_subject text, actor_incarnation uuid
) RETURNS TABLE (seen_event bigint, withdrawn boolean)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
    SELECT public.portal_work_latest_event(project, workspace, NULL),
      EXISTS (SELECT 1 FROM public.portal_order_withdrawals v WHERE v.order_id = o.id)
    FROM public.portal_orders o
    JOIN public.portal_memberships m
      ON (m.incarnation, m.issuer, m.subject, m.role) = (actor_incarnation, actor_issuer, actor_subject, 'operator')
    WHERE (o.request_id, o.client_id) = (project, workspace) AND NOT m.revoked
      AND NOT EXISTS (SELECT 1 FROM public.portal_workspace_settings s WHERE s.workspace_id = workspace AND s.closed_at IS NOT NULL)
      AND NOT EXISTS (SELECT 1 FROM public.portal_project_handoffs h WHERE (h.request_id, h.client_id) = (project, workspace))
      AND NOT EXISTS (
          SELECT 1 FROM public.portal_work_leases l
          WHERE (l.request_id, l.client_id) = (project, workspace)
            AND l.authorization_id IS NULL AND l.released_at IS NULL AND l.expires_at > statement_timestamp()
      )
      AND NOT EXISTS (
          SELECT 1 FROM public.portal_project_handoff_candidate(project, workspace, actor_issuer, actor_subject, actor_incarnation)
      )
$$;
REVOKE ALL ON FUNCTION public.portal_project_closeout_candidate(text,text,text,text,uuid) FROM PUBLIC;

CREATE FUNCTION public.portal_project_closeout_note(
    project text, workspace text, actor_issuer text, actor_subject text, actor_incarnation uuid
) RETURNS text
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
    SELECT coalesce((
        SELECT e.note FROM public.portal_project_handoffs h
        JOIN public.portal_work_events e ON e.seq = h.finished_event
        JOIN public.portal_memberships m ON m.incarnation = actor_incarnation
        WHERE (h.request_id, h.client_id) = (project, workspace) AND h.ready_event IS NULL
          AND (m.issuer, m.subject, m.role) = (actor_issuer, actor_subject, 'operator') AND NOT m.revoked
    ), '')
$$;
REVOKE ALL ON FUNCTION public.portal_project_closeout_note(text,text,text,text,uuid) FROM PUBLIC;

CREATE FUNCTION public.portal_record_project_closeout(
    project text, workspace text, actor_issuer text, actor_subject text, actor_incarnation uuid,
    seen bigint, event_key text, verified_outcome text, evidence text, queue_review boolean
) RETURNS text
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    saved record;
    candidate record;
    result text;
    queue_setting text := coalesce(current_setting('portal.queue_review_invitation', true), '');
BEGIN
    IF current_setting('transaction_isolation') <> 'read committed'
      OR NOT coalesce(verified_outcome IN ('complete', 'partial'), false)
      OR NOT coalesce(seen >= 0 AND char_length(evidence) BETWEEN 1 AND 500 AND evidence ~ '[^[:space:]]', false) THEN
        RETURN 'conflict';
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM public.portal_memberships m
        WHERE (m.incarnation, m.issuer, m.subject, m.role) = (actor_incarnation, actor_issuer, actor_subject, 'operator')
          AND NOT m.revoked FOR SHARE
    ) THEN RETURN 'denied'; END IF;
    PERFORM public.portal_lock_work_slot(project, workspace, NULL, NULL);

    SELECT h.ready_event, h.outcome, e.submission_key, e.operator_issuer, e.operator_subject, e.note INTO saved
    FROM public.portal_project_handoffs h, public.portal_work_events e
    WHERE (h.request_id, h.client_id, h.finished_event) = (project, workspace, e.seq);
    IF FOUND THEN
        RETURN CASE WHEN saved.ready_event IS NULL
          AND (saved.outcome, saved.submission_key, saved.operator_issuer, saved.operator_subject, saved.note)
            IS NOT DISTINCT FROM (verified_outcome, event_key, actor_issuer, actor_subject, evidence)
          THEN 'recorded' ELSE 'conflict' END;
    END IF;
    SELECT * INTO candidate FROM public.portal_project_closeout_candidate(project, workspace, actor_issuer, actor_subject, actor_incarnation);
    IF NOT FOUND OR candidate.seen_event <> seen OR (candidate.withdrawn AND verified_outcome <> 'partial')
      OR EXISTS (SELECT 1 FROM public.portal_work_events e WHERE (e.request_id, e.submission_key) = (project, event_key)) THEN
        RETURN 'conflict';
    END IF;

    result := public.portal_record_work_event(project, NULL, actor_issuer, actor_subject, actor_incarnation,
        seen, event_key, 'finished', NULL, evidence);
    IF result <> 'recorded' THEN RETURN result; END IF;
    PERFORM set_config('portal.queue_review_invitation', CASE WHEN queue_review THEN 'on' ELSE '' END, true);
    INSERT INTO public.portal_project_handoffs(request_id, client_id, finished_event, outcome, verified_at)
    SELECT e.request_id, e.client_id, e.seq, verified_outcome, e.recorded_at
    FROM public.portal_work_events e
    WHERE (e.request_id, e.client_id, e.submission_key, e.kind) = (project, workspace, event_key, 'finished');
    IF NOT FOUND THEN RAISE EXCEPTION 'verified closeout was not recorded'; END IF;
    PERFORM set_config('portal.queue_review_invitation', queue_setting, true);
    RETURN 'recorded';
END;
$$;
REVOKE ALL ON FUNCTION public.portal_record_project_closeout(text,text,text,text,uuid,bigint,text,text,text,boolean) FROM PUBLIC;

CREATE TABLE public.portal_project_feedback (
    request_id text NOT NULL,
    client_id text NOT NULL,
    outcome text NOT NULL CHECK (outcome IN ('works', 'problem', 'question')),
    details text NOT NULL CHECK (char_length(details) <= 1000 AND (outcome = 'works' OR btrim(details) <> '')),
    received_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (request_id, client_id),
    FOREIGN KEY (request_id, client_id) REFERENCES public.portal_project_handoffs(request_id, client_id) ON DELETE CASCADE
);
REVOKE ALL ON public.portal_project_feedback FROM PUBLIC;

CREATE FUNCTION public.portal_record_project_feedback(
    project text, workspace text, actor_issuer text, actor_subject text, actor_incarnation uuid,
    delivered_event bigint, answer text, description text
) RETURNS text
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    same boolean;
BEGIN
    IF current_setting('transaction_isolation') <> 'read committed'
      OR NOT coalesce(answer IN ('works', 'problem', 'question') AND char_length(description) <= 1000
        AND (answer = 'works' OR btrim(description) <> ''), false) THEN
        RETURN 'conflict';
    END IF;
    PERFORM m.incarnation
    FROM public.portal_memberships m
    WHERE m.incarnation = actor_incarnation AND m.issuer = actor_issuer AND m.subject = actor_subject
      AND m.client_id = workspace AND m.role = 'client' AND NOT m.revoked
    FOR SHARE OF m;
    IF NOT FOUND THEN RETURN 'denied'; END IF;
    IF NOT EXISTS (
        SELECT 1 FROM public.portal_project_handoffs h
        WHERE h.request_id = project AND h.client_id = workspace AND h.finished_event = delivered_event
          AND NOT EXISTS (SELECT 1 FROM public.portal_workspace_settings s
                          WHERE s.workspace_id = workspace AND s.closed_at IS NOT NULL)
    ) THEN
        RETURN 'missing';
    END IF;
    INSERT INTO public.portal_project_feedback(request_id, client_id, outcome, details)
    VALUES (project, workspace, answer, description)
    ON CONFLICT (request_id, client_id) DO NOTHING;
    IF FOUND THEN RETURN 'recorded'; END IF;
    SELECT f.outcome = answer AND f.details = description INTO same
    FROM public.portal_project_feedback f
    WHERE f.request_id = project AND f.client_id = workspace;
    RETURN CASE WHEN same THEN 'recorded' ELSE 'conflict' END;
END;
$$;
REVOKE ALL ON FUNCTION public.portal_record_project_feedback(text,text,text,text,uuid,bigint,text,text) FROM PUBLIC;

-- A customer can download the finished code of a delivered project (#901). The function
-- names the project's repository to a current member of its workspace, and nothing to
-- anyone else. A repository that two workspaces share is never named.
CREATE FUNCTION public.portal_project_code(
    project text, workspace text, viewer_issuer text, viewer_subject text, viewer_incarnation uuid
) RETURNS text
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
    SELECT target.repository
    FROM public.portal_project_handoffs h
    CROSS JOIN LATERAL (SELECT public.portal_work_repository(project,workspace) AS repository) target
    WHERE (h.request_id,h.client_id) = (project,workspace) AND h.outcome = 'complete'
      AND target.repository IS NOT NULL
      AND EXISTS (
          SELECT 1 FROM public.portal_memberships m
          WHERE (m.issuer,m.subject,m.incarnation) = (viewer_issuer,viewer_subject,viewer_incarnation)
            AND m.client_id = workspace AND m.role = 'client' AND NOT m.revoked
      )
      AND NOT EXISTS (SELECT 1 FROM public.portal_work_targets other
                      WHERE other.repository = target.repository AND other.client_id <> workspace)
      AND NOT EXISTS (SELECT 1 FROM public.portal_workspace_settings s
                      WHERE s.workspace_id = workspace AND s.closed_at IS NOT NULL)
      AND NOT EXISTS (SELECT 1 FROM public.portal_orders o JOIN public.portal_order_withdrawals w ON w.order_id = o.id
                      WHERE (o.request_id,o.client_id) = (project,workspace))
$$;
REVOKE ALL ON FUNCTION public.portal_project_code(text,text,text,text,uuid) FROM PUBLIC;

-- One row per download, written before the code is sent.
CREATE TABLE public.portal_code_downloads (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    request_id text NOT NULL,
    client_id text NOT NULL,
    client_issuer text NOT NULL,
    client_subject text NOT NULL,
    repository text NOT NULL,
    revision text NOT NULL CHECK (revision ~ '^[0-9a-f]{40}$'),
    downloaded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    FOREIGN KEY (request_id,client_id) REFERENCES public.portal_requests(id,client_id) ON DELETE CASCADE
);
CREATE INDEX portal_code_downloads_project ON public.portal_code_downloads(request_id,downloaded_at);
REVOKE ALL ON public.portal_code_downloads FROM PUBLIC;

CREATE TABLE public.portal_project_content_inventory (
  revision bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  request_id text NOT NULL,
  client_id text NOT NULL,
  status text NOT NULL CHECK (status IN ('undecided','none','records')),
  operator_issuer text NOT NULL,
  operator_subject text NOT NULL,
  recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  FOREIGN KEY (request_id,client_id) REFERENCES public.portal_hosting_entitlements(request_id,client_id) ON DELETE CASCADE
);

CREATE INDEX portal_project_content_inventory_latest
  ON public.portal_project_content_inventory (request_id,client_id,revision DESC);

REVOKE ALL ON TABLE public.portal_project_content_inventory FROM PUBLIC;

CREATE FUNCTION public.portal_operator_project_content_inventory(
  project text, workspace text, viewer_issuer text, viewer_subject text, viewer_incarnation uuid
) RETURNS TABLE (status text, revision bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
  SELECT coalesce(latest.status,'undecided'),coalesce(latest.revision,0)
  FROM public.portal_hosting_entitlements h
  LEFT JOIN LATERAL (
    SELECT i.status,i.revision FROM public.portal_project_content_inventory i
    WHERE (i.request_id,i.client_id)=(h.request_id,h.client_id)
    ORDER BY i.revision DESC LIMIT 1
  ) latest ON true
  WHERE (h.request_id,h.client_id)=(project,workspace)
    AND NOT EXISTS (SELECT 1 FROM public.portal_workspace_settings s
                    WHERE s.workspace_id=workspace AND s.closed_at IS NOT NULL)
    AND EXISTS (SELECT 1 FROM public.portal_memberships m
                WHERE (m.issuer,m.subject,m.incarnation)=(viewer_issuer,viewer_subject,viewer_incarnation)
                  AND m.role='operator' AND NOT m.revoked)
$$;
REVOKE ALL ON FUNCTION public.portal_operator_project_content_inventory(text,text,text,text,uuid) FROM PUBLIC;

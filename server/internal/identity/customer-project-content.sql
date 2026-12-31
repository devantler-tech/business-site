-- The customer reads only the latest answer for their own hosted project: what it
-- stores besides the code. An open question is 'undecided', never 'none'.
CREATE FUNCTION public.portal_customer_project_content(
    project text, workspace text, viewer_issuer text, viewer_subject text, viewer_incarnation uuid
) RETURNS text
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
    SELECT coalesce((SELECT i.status FROM public.portal_project_content_inventory i
                     WHERE (i.request_id,i.client_id)=(h.request_id,h.client_id)
                     ORDER BY i.revision DESC LIMIT 1),'undecided')
    FROM public.portal_hosting_entitlements h
    JOIN public.portal_memberships viewer
      ON (viewer.issuer,viewer.subject,viewer.incarnation)=(viewer_issuer,viewer_subject,viewer_incarnation)
     AND viewer.role='client' AND viewer.client_id=h.client_id AND NOT viewer.revoked
    LEFT JOIN public.portal_workspace_settings home ON home.workspace_id=h.client_id
    WHERE h.request_id=project AND h.client_id=workspace AND home.closed_at IS NULL
$$;
REVOKE ALL ON FUNCTION public.portal_customer_project_content(text,text,text,text,uuid) FROM PUBLIC;

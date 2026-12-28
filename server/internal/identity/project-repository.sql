-- The operator can correct the repository of a project (#1962), so only the newest entry of
-- another customer's project keeps it back. All other conditions are those of
-- project-code.sql.
CREATE OR REPLACE FUNCTION public.portal_project_code(
    project text, workspace text, viewer_issuer text, viewer_subject text, viewer_incarnation uuid
) RETURNS text LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp
AS $$
    SELECT latest.name FROM (SELECT public.portal_work_repository(project,workspace) AS name) latest
    WHERE NOT EXISTS (
        SELECT 1 FROM public.portal_work_targets t
        WHERE t.repository = latest.name AND t.client_id <> workspace
          AND public.portal_work_repository(t.request_id,t.client_id) = latest.name
      )
      AND (project,workspace) IN (SELECT request_id,client_id FROM public.portal_project_handoffs WHERE outcome = 'complete')
      AND (project,workspace) NOT IN (
        SELECT o.request_id,o.client_id FROM public.portal_order_withdrawals w JOIN public.portal_orders o ON o.id = w.order_id)
      AND workspace NOT IN (SELECT workspace_id FROM public.portal_workspace_settings WHERE closed_at IS NOT NULL)
      AND (viewer_issuer,viewer_subject,viewer_incarnation,workspace) IN (
        SELECT issuer,subject,incarnation,client_id FROM public.portal_memberships WHERE role = 'client' AND NOT revoked)
$$;

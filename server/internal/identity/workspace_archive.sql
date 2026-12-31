-- An operator may put a customer away while the last month of hosting
-- or the collection period is still running. Neither sign-in nor the
-- retention clock depends on this mark.
CREATE TABLE public.portal_workspace_archives (
  workspace_id text PRIMARY KEY REFERENCES public.portal_workspaces(id) ON DELETE CASCADE,
  archived_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  operator_issuer text NOT NULL,
  operator_subject text NOT NULL
);
REVOKE ALL ON public.portal_workspace_archives FROM PUBLIC;

CREATE FUNCTION public.portal_archive_workspace(
  actor_issuer text, actor_subject text, actor_incarnation uuid, workspace text, expected_archive timestamptz
) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
BEGIN
  -- Follow delivery's lock order. Recheck all the customer's projects
  -- after waiting for any concurrent order or handoff.
  PERFORM pg_advisory_xact_lock(1869820518,hashtext(r.id))
    FROM public.portal_requests r WHERE r.client_id=workspace AND r.project_order_id IS NULL ORDER BY r.id;
  PERFORM 1 FROM public.portal_requests r WHERE r.client_id=workspace AND r.project_order_id IS NULL ORDER BY r.id FOR UPDATE;
  PERFORM pg_advisory_xact_lock(1869820525,hashtext(workspace));
  IF public.portal_cleanup_operator(actor_issuer,actor_subject,actor_incarnation) IS NOT TRUE
    OR workspace IS NULL OR workspace='devantler-tech'
    OR EXISTS (SELECT 1 FROM public.portal_memberships WHERE client_id=workspace AND role='operator')
    OR EXISTS (SELECT 1 FROM public.portal_workspace_settings WHERE workspace_id=workspace AND closed_at IS NOT NULL)
  THEN
    RETURN false;
  END IF;

  IF expected_archive IS NOT NULL THEN
    DELETE FROM public.portal_workspace_archives WHERE workspace_id=workspace AND archived_at=expected_archive;
  ELSE
    PERFORM 1 FROM public.portal_work_lease_slot WHERE singleton FOR UPDATE;
    IF EXISTS (SELECT 1 FROM public.portal_requests r WHERE r.client_id=workspace AND r.project_order_id IS NULL
        AND public.portal_project_close_reason(r.id) IS DISTINCT FROM '') THEN
      RETURN false;
    END IF;
    -- Include customers whose membership or invitation predates the workspace register.
    INSERT INTO public.portal_workspaces(id) SELECT workspace
      WHERE EXISTS (SELECT 1 FROM public.portal_memberships WHERE issuer=actor_issuer AND client_id=workspace)
        OR EXISTS (SELECT 1 FROM public.portal_invitations WHERE issuer=actor_issuer AND client_id=workspace
          AND NOT revoked AND expires_at>clock_timestamp())
      ON CONFLICT DO NOTHING;
    INSERT INTO public.portal_workspace_archives(workspace_id,operator_issuer,operator_subject)
      SELECT id,actor_issuer,actor_subject FROM public.portal_workspaces WHERE id=workspace
      ON CONFLICT DO NOTHING;
  END IF;
  IF NOT FOUND THEN
    RETURN false;
  END IF;
  INSERT INTO public.portal_operator_audit(actor_issuer,actor_subject,actor_kind,action,target,outcome)
    VALUES(actor_issuer,actor_subject,'operator',
      CASE WHEN expected_archive IS NULL THEN 'workspaces.archived' ELSE 'workspaces.reopened' END,workspace,'allowed');
  RETURN true;
END;
$$;
REVOKE ALL ON FUNCTION public.portal_archive_workspace(text,text,uuid,text,timestamptz) FROM PUBLIC;

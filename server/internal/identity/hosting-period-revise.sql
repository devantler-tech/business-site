-- An operator corrects one existing period by appending a revision and moving
-- only that period's head. The accepted terms stay those the period records;
-- neither function lets the runtime role reach the hosting ledgers directly.
CREATE FUNCTION public.portal_operator_hosting_periods(
  project text, workspace text, issuer text, subject text, operator_incarnation uuid, listed integer
) RETURNS TABLE(period_id text, revision integer, state text, proposal_version integer, starts_at timestamptz, ends_at timestamptz)
LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
SELECT r.period_id::text,r.revision,r.state,r.proposal_version,r.starts_at,r.ends_at
FROM public.portal_hosting_period_heads h
JOIN public.portal_hosting_period_revisions r USING(request_id,client_id,period_id,revision)
WHERE h.request_id=portal_operator_hosting_periods.project AND h.client_id=portal_operator_hosting_periods.workspace
  AND EXISTS (SELECT 1 FROM public.portal_memberships m
    WHERE m.issuer=portal_operator_hosting_periods.issuer AND m.subject=portal_operator_hosting_periods.subject
      AND m.incarnation=portal_operator_hosting_periods.operator_incarnation AND m.role='operator' AND NOT m.revoked)
  AND NOT EXISTS (SELECT 1 FROM public.portal_workspace_settings w
    WHERE w.workspace_id=portal_operator_hosting_periods.workspace AND w.closed_at IS NOT NULL)
ORDER BY r.starts_at DESC,r.period_id
LIMIT greatest(0,least(listed,101))
$$;
REVOKE ALL ON FUNCTION public.portal_operator_hosting_periods(text,text,text,text,uuid,integer) FROM PUBLIC;

CREATE FUNCTION public.portal_revise_hosting_period(
  project text, actor_issuer text, actor_subject text, actor_incarnation uuid,
  period text, expected_revision integer, revised_state text, bound_start timestamptz, bound_end timestamptz
) RETURNS text
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
  workspace text;
  current_head record;
BEGIN
  IF current_setting('transaction_isolation')<>'read committed' OR
    project IS NULL OR actor_incarnation IS NULL OR period IS NULL OR
    expected_revision IS NULL OR expected_revision<1 OR
    revised_state IS NULL OR revised_state NOT IN ('agreed','cancelled','disputed') OR
    bound_start IS NULL OR bound_end IS NULL OR
    NOT isfinite(bound_start) OR NOT isfinite(bound_end) OR bound_start>=bound_end THEN
    RETURN 'conflict';
  END IF;

  SELECT q.client_id INTO workspace FROM public.portal_requests q WHERE q.id=project;
  IF NOT FOUND THEN RETURN 'missing'; END IF;

  -- Same order as the recording function: workspace, membership, entitlement.
  -- Each later statement reads a fresh snapshot after the preceding wait.
  PERFORM pg_advisory_xact_lock(1869820525,hashtext(workspace));
  IF NOT EXISTS (SELECT 1 FROM public.portal_requests q WHERE q.id=project AND q.client_id=workspace)
    OR EXISTS (SELECT 1 FROM public.portal_workspace_settings w WHERE w.workspace_id=workspace AND w.closed_at IS NOT NULL) THEN
    RETURN 'missing';
  END IF;
  PERFORM 1 FROM public.portal_memberships m
    WHERE m.issuer=actor_issuer AND m.subject=actor_subject AND m.incarnation=actor_incarnation
      AND m.role='operator' AND NOT m.revoked FOR SHARE OF m;
  IF NOT FOUND THEN RETURN 'denied'; END IF;

  PERFORM 1 FROM public.portal_hosting_entitlements e WHERE e.request_id=project AND e.client_id=workspace FOR UPDATE;
  IF NOT FOUND THEN RETURN 'conflict'; END IF;
  SELECT r.* INTO current_head
    FROM public.portal_hosting_period_heads h
    JOIN public.portal_hosting_period_revisions r USING(request_id,client_id,period_id,revision)
    WHERE h.request_id=project AND h.client_id=workspace AND h.period_id=period;
  IF NOT FOUND THEN RETURN 'conflict'; END IF;

  IF current_head.revision<>expected_revision THEN
    -- A repeat of the revision this operator already saved changes nothing.
    IF current_head.revision-1=expected_revision AND current_head.state=revised_state
      AND current_head.starts_at=bound_start AND current_head.ends_at=bound_end
      AND current_head.operator_incarnation=actor_incarnation THEN RETURN 'recorded'; END IF;
    RETURN 'conflict';
  END IF;
  -- An unchanged correction would end the period's authorizations for nothing.
  IF current_head.state=revised_state AND current_head.starts_at=bound_start AND current_head.ends_at=bound_end THEN
    RETURN 'conflict';
  END IF;
  IF EXISTS (
    SELECT 1 FROM public.portal_hosting_period_heads h
    JOIN public.portal_hosting_period_revisions r USING(request_id,client_id,period_id,revision)
    WHERE h.request_id=project AND h.client_id=workspace AND h.period_id<>period
      AND r.starts_at<bound_end AND bound_start<r.ends_at
  ) THEN RETURN 'conflict'; END IF;

  INSERT INTO public.portal_hosting_period_revisions(
    request_id,client_id,period_id,revision,acceptance_id,proposal_version,content_hash,starts_at,ends_at,scope,state,operator_incarnation
  ) VALUES(project,workspace,period,current_head.revision+1,current_head.acceptance_id,current_head.proposal_version,
    current_head.content_hash,bound_start,bound_end,current_head.scope,revised_state,actor_incarnation);
  UPDATE public.portal_hosting_period_heads h SET revision=current_head.revision+1
    WHERE h.request_id=project AND h.client_id=workspace AND h.period_id=period AND h.revision=current_head.revision;
  IF NOT FOUND THEN RAISE EXCEPTION 'hosting period head changed under its lock' USING ERRCODE='40001'; END IF;
  RETURN 'recorded';
END;
$$;
REVOKE ALL ON FUNCTION public.portal_revise_hosting_period(text,text,text,uuid,text,integer,text,timestamptz,timestamptz) FROM PUBLIC;

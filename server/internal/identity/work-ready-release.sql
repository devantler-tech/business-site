-- A new readiness report requires a fresh appraisal of the same leased work.
-- Recording a pause or hold still lets a worker relinquish an open window.
CREATE FUNCTION public.portal_release_work_checked(
  worker text, held_fence bigint, release_key text, seen bigint, outcome text, release_note text, pull_request text, observed_revision bigint
) RETURNS text
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
  held public.portal_work_leases;
  saved public.portal_work_events;
  event_kind text := CASE WHEN outcome IN ('paused','ready') THEN outcome ELSE 'held' END;
  event_reason text := CASE WHEN outcome IN ('paused','ready') THEN NULL ELSE outcome END;
  at timestamptz;
BEGIN
  IF current_setting('transaction_isolation')<>'read committed' OR release_note IS NULL THEN RETURN 'conflict'; END IF;
  SELECT l.* INTO held FROM public.portal_work_leases l WHERE (l.fence,l.actor_key)=(held_fence,worker);
  PERFORM public.portal_lock_work_slot(held.request_id,held.client_id,held.approval_id,held.authorization_id);
  SELECT l.* INTO held FROM public.portal_work_leases l WHERE (l.fence,l.actor_key)=(held_fence,worker) FOR UPDATE;
  IF NOT FOUND THEN RETURN 'lost'; END IF;
  at := clock_timestamp();
  SELECT e.* INTO saved FROM public.portal_work_events e WHERE (e.request_id,e.submission_key)=(held.request_id,release_key);
  IF FOUND THEN
    RETURN CASE WHEN (saved.fence,saved.kind,saved.reason,saved.note,saved.reference)
      IS NOT DISTINCT FROM (held.fence,event_kind,event_reason,release_note,pull_request) THEN 'recorded' ELSE 'changed' END;
  END IF;
  IF at>=coalesce(held.released_at,held.expires_at) THEN RETURN 'lost'; END IF;
  IF event_kind='ready' THEN
    IF observed_revision IS NULL THEN RETURN 'stopped'; END IF;
    IF NOT public.portal_lock_work_queue_revision(observed_revision) THEN RETURN 'stale'; END IF;
    at := clock_timestamp();
    IF at>=coalesce(held.released_at,held.expires_at) THEN RETURN 'lost'; END IF;
    IF pull_request IS NOT NULL AND NOT starts_with(pull_request,'https://github.com/'||held.repository||'/pull/') THEN
      RETURN 'conflict';
    END IF;
    IF held.repository IS NULL
      OR public.portal_work_item_open(held.class,held.request_id,held.client_id,held.authorization_id) IS NOT TRUE
      OR public.portal_work_repository(held.request_id,held.client_id) IS DISTINCT FROM held.repository
      OR NOT EXISTS (
        SELECT 1 FROM public.portal_work_current c
        JOIN public.portal_work_approvals a
          ON (a.id,a.request_id,a.client_id)=(c.approval_id,c.request_id,c.client_id)
        WHERE held.class='project'
        AND (c.request_id,c.client_id,c.approval_id,c.generation)=
          (held.request_id,held.client_id,held.approval_id,held.approval_generation)
        AND at<a.expires_at
        AND NOT EXISTS (SELECT 1 FROM public.portal_work_revocations r WHERE r.approval_id=a.id)
        UNION ALL
        SELECT 1 FROM public.portal_maintenance_authorizations d
        WHERE held.class='maintenance'
        AND (d.request_id,d.client_id,d.authorization_id)=(held.request_id,held.client_id,held.authorization_id)
        AND NOT EXISTS (SELECT 1 FROM public.portal_maintenance_revocations v
          WHERE (v.request_id,v.client_id,v.authorization_id)=(d.request_id,d.client_id,d.authorization_id))
        AND public.portal_maintenance_authority(d.request_id,d.client_id,d.period_id,d.revision,d.operator_incarnation,at)='valid'
      ) THEN RETURN 'stopped'; END IF;
  END IF;
  IF public.portal_work_latest_event(held.request_id,held.client_id,held.authorization_id) IS DISTINCT FROM seen
    OR EXISTS (SELECT 1 FROM public.portal_work_leases l WHERE (l.actor_key,l.submission_key)=(worker,release_key))
    -- One key is one release, also of another project.
    OR EXISTS (SELECT 1 FROM public.portal_work_events e JOIN public.portal_work_leases l ON l.fence=e.fence
      WHERE (l.actor_key,e.submission_key)=(worker,release_key)) THEN RETURN 'changed'; END IF;
  BEGIN
    UPDATE public.portal_work_leases l SET released_at=at WHERE l.fence=held.fence;
    INSERT INTO public.portal_work_events(request_id,client_id,authorization_id,fence,submission_key,kind,reason,note,reference)
      VALUES(held.request_id,held.client_id,held.authorization_id,held.fence,release_key,event_kind,event_reason,release_note,pull_request);
  EXCEPTION WHEN check_violation OR not_null_violation THEN RETURN 'conflict';
  END;
  RETURN 'recorded';
END;
$$;
REVOKE ALL ON FUNCTION public.portal_release_work_checked(text,bigint,text,bigint,text,text,text,bigint) FROM PUBLIC;

-- Older callers keep their release path and can replay an already recorded answer.
CREATE OR REPLACE FUNCTION public.portal_release_work(
  worker text, held_fence bigint, release_key text, seen bigint, outcome text, release_note text, pull_request text
) RETURNS text
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
SELECT public.portal_release_work_checked(worker,held_fence,release_key,seen,outcome,release_note,pull_request,NULL::bigint)
$$;
REVOKE ALL ON FUNCTION public.portal_release_work(text,bigint,text,bigint,text,text,text) FROM PUBLIC;

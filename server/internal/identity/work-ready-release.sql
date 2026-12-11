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

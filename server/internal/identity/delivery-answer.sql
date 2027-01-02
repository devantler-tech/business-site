-- The customer can reject one specific change or accept one specific
-- project. Only a project confirmation records handoff and existing feedback.
CREATE FUNCTION public.portal_answer_delivery(project text,workspace text,actor_issuer text,actor_subject text,
    actor_incarnation uuid,seen bigint,event_key text,answer text,description text,
    expected_approval text,expected_generation bigint,observed_revision bigint)
RETURNS text LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    item record;
    delivered bigint;
    accepted boolean := answer='works';
BEGIN
    IF current_setting('transaction_isolation')<>'read committed' OR
       NOT coalesce(answer IN ('works','problem') AND char_length(description)<=1000
         AND (accepted OR btrim(description)<>''),false) THEN RETURN 'conflict'; END IF;
    PERFORM 1 FROM public.portal_memberships m
      WHERE (m.incarnation,m.issuer,m.subject,m.client_id,m.role)=(actor_incarnation,actor_issuer,actor_subject,workspace,'client')
      AND NOT m.revoked FOR SHARE;
    IF NOT FOUND THEN RETURN 'denied'; END IF;
    SELECT * INTO item FROM public.portal_delivery_history() d
      WHERE (d.request_id,d.client_id,d.event,d.reason)=(project,workspace,seen,'');
    IF NOT FOUND OR NOT (item.state='waiting' AND item.class='project'
        OR NOT accepted AND item.state='finished' AND item.class<>'project')
      OR EXISTS (SELECT 1 FROM public.portal_delivery_answers a WHERE a.ready_event=item.ready_event)
    THEN RETURN 'outdated'; END IF;
    PERFORM public.portal_lock_work_slot(project,workspace,expected_approval,item.task);
    IF public.portal_work_latest_event(project,workspace,item.task) IS DISTINCT FROM seen
      OR NOT public.portal_lock_work_queue_revision(observed_revision)
      OR EXISTS (SELECT 1 FROM public.portal_workspace_settings s WHERE s.workspace_id=workspace AND s.closed_at IS NOT NULL)
      OR EXISTS (SELECT 1 FROM public.portal_request_closures q WHERE (q.request_id,q.client_id)=(project,workspace) AND
         (item.class<>'maintenance' OR q.client_issuer IS NOT NULL))
    THEN RETURN 'outdated'; END IF;
    IF accepted AND NOT EXISTS (
        SELECT 1 FROM public.portal_work_events e JOIN public.portal_work_leases l ON l.fence=e.fence
        WHERE e.seq=item.ready_event AND e.kind='ready' AND e.seq=seen AND l.class='project'
          AND (l.approval_id,l.approval_generation)=(expected_approval,expected_generation)
          AND l.repository=public.portal_work_repository(project,workspace)
          AND NOT EXISTS (SELECT 1 FROM public.portal_project_handoffs h WHERE (h.request_id,h.client_id)=(project,workspace))
    ) THEN RETURN 'outdated'; END IF;
    IF public.portal_record_work_event(project,item.task,'urn:portal:delivery',actor_incarnation::text,
        NULL,seen,event_key,CASE WHEN accepted THEN 'finished' ELSE 'resumed' END,NULL,NULL,workspace)
        IS DISTINCT FROM 'recorded' THEN RETURN 'outdated'; END IF;
    delivered := public.portal_work_latest_event(project,workspace,item.task);
    INSERT INTO public.portal_delivery_answers(ready_event,answer_event,incarnation,confirmed,details)
    VALUES(item.ready_event,delivered,actor_incarnation,accepted,description);
    IF accepted THEN
        INSERT INTO public.portal_project_handoffs(request_id,client_id,ready_event,finished_event,outcome,verified_at)
        VALUES(project,workspace,seen,delivered,'complete',clock_timestamp());
        RETURN public.portal_record_project_feedback(project,workspace,actor_issuer,actor_subject,actor_incarnation,delivered,'works',description);
    END IF;
    RETURN 'recorded';
END;
$$;
REVOKE ALL ON FUNCTION public.portal_answer_delivery(text,text,text,text,uuid,bigint,text,text,text,text,bigint,bigint) FROM PUBLIC;

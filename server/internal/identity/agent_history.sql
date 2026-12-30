-- The activity reader can see the same stops as the decision page. No lease,
-- employee identity, repository, payment reference or write key leaves SQL.
CREATE FUNCTION public.portal_agent_history(item text, actor_issuer text, actor_subject text, actor_incarnation uuid)
RETURNS TABLE(project text, request_key text, project_title text, title text, customer text, task text,
  source text, kind text, reason text, detail text, seq bigint, happened timestamptz, paused boolean, danish text, result_url text, human boolean)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
WITH requests AS MATERIALIZED (
  SELECT q.id,q.client_id,q.brief,q.submitted_at,q.started_by_operator,
    coalesce(v.title,q.title) AS title,coalesce(w.display_name,'') AS customer,
    coalesce(o.request_id,q.id) AS project,state.paused,
    CASE WHEN q.project_order_id IS NULL THEN 'project' ELSE 'pace' END AS source
  FROM public.portal_requests q
  CROSS JOIN LATERAL (SELECT bool_or(s.paused) AS paused FROM public.portal_work_pause_scopes(q.id,q.client_id) s
    HAVING count(*)>0) state
  LEFT JOIN public.portal_orders o ON (o.id,o.client_id)=(q.project_order_id,q.client_id)
  LEFT JOIN public.portal_workspace_settings w ON w.workspace_id=q.client_id
  LEFT JOIN LATERAL (SELECT r.title FROM public.portal_request_revisions r
    WHERE (r.request_id,r.client_id)=(q.id,q.client_id) ORDER BY r.revision DESC LIMIT 1) v ON true
  WHERE w.closed_at IS NULL AND (item='' OR q.id=item OR o.request_id=item)
    AND EXISTS (SELECT 1 FROM public.portal_memberships m WHERE NOT m.revoked
      AND (m.issuer,m.subject,m.incarnation,m.role)=(actor_issuer,actor_subject,actor_incarnation,'operator'))
), events AS (
  SELECT q.id, '' AS task,q.source,CASE WHEN q.started_by_operator THEN 'brief' ELSE 'request' END AS kind,
    '' AS reason,q.brief AS detail,0::bigint AS seq,q.submitted_at AS happened,true AS human FROM requests q
  UNION ALL
  SELECT q.id,'',q.source,'revision','',r.brief,r.revision,r.recorded_at,true
    FROM requests q JOIN public.portal_request_revisions r ON r.request_id=q.id
  UNION ALL
  SELECT q.id,'',q.source,'order',CASE WHEN o.one_time_minor>0 AND o.collection<>'internal'
    AND NOT EXISTS (SELECT 1 FROM public.portal_order_charges c WHERE c.order_id=o.id
      AND c.period='acceptance' AND c.state='settled') THEN 'payment' ELSE '' END,'',0,o.placed_at,true
    FROM requests q JOIN public.portal_orders o ON o.request_id=q.id
  UNION ALL
  SELECT q.id,'',q.source,'delivered','','',0,c.completed_at,true FROM requests q
    JOIN public.portal_orders o ON o.request_id=q.id JOIN public.portal_order_completions c ON c.order_id=o.id
    WHERE NOT EXISTS (SELECT 1 FROM public.portal_project_handoffs h WHERE h.request_id=q.id)
  UNION ALL
  SELECT q.id,a.authorization_id,'maintenance','task','','',0,a.recorded_at,true
    FROM requests q JOIN public.portal_maintenance_authorizations a ON a.request_id=q.id
  UNION ALL
  SELECT q.id,r.authorization_id,'maintenance','revoked','','',0,r.recorded_at,true
    FROM requests q JOIN public.portal_maintenance_revocations r ON r.request_id=q.id
  UNION ALL
  SELECT q.id,coalesce(l.authorization_id::text,''),CASE WHEN l.authorization_id IS NULL THEN q.source ELSE 'maintenance' END,
    CASE WHEN statement_timestamp()<coalesce(l.released_at,l.expires_at) THEN 'working' ELSE 'started' END,'','',0,l.acquired_at,false
    FROM requests q JOIN public.portal_work_leases l ON l.request_id=q.id
    WHERE l.turn=l.fence OR statement_timestamp()<coalesce(l.released_at,l.expires_at)
  UNION ALL
  SELECT q.id,coalesce(e.authorization_id::text,''),CASE WHEN e.authorization_id IS NULL THEN q.source ELSE 'maintenance' END,
    CASE WHEN d.reason<>'' THEN CASE WHEN e.kind='held' THEN 'delivery-stop' ELSE 'delivery-retry' END
         WHEN d.reason='' THEN CASE WHEN e.kind='finished' THEN 'delivery-live' ELSE 'delivery-review' END
         WHEN a.confirmed THEN 'delivery-confirmed' WHEN NOT a.confirmed THEN 'delivery-problem'
         WHEN v.event IS NOT NULL THEN CASE WHEN v.reason='' AND v.question<>'' THEN 'question-asked' ELSE 'question-blocked' END
         WHEN r.maintainer THEN 'question-referred' WHEN NOT r.maintainer THEN 'question-reply'
         WHEN e.customer_reply IS NOT NULL THEN 'refused'
         WHEN h.outcome='partial' THEN 'partial' WHEN h.outcome='complete' THEN 'delivered'
         WHEN e.failed THEN 'failed' ELSE coalesce(e.reviewed_class,e.kind) END,
    coalesce(d.reason,v.reason,CASE WHEN r.event IS NULL AND a.answer_event IS NULL THEN e.reason END,CASE WHEN item='' AND e.reviewed_class='feature' AND NOT EXISTS
      (SELECT 1 FROM public.portal_pace_funding(q.id,q.client_id,statement_timestamp())) THEN 'payment' END,''),
    CASE WHEN v.event IS NOT NULL THEN v.question
         WHEN d.reason='' THEN d.summary_en WHEN d.reason<>'' THEN ''
         ELSE coalesce(r.answer,a.details,e.customer_reply,e.note,'') END,e.seq,e.recorded_at,
    e.fence IS NULL AND e.reviewer IS NULL AND d.result_event IS NULL
    FROM requests q JOIN public.portal_work_events e ON e.request_id=q.id
    LEFT JOIN public.portal_project_handoffs h ON h.finished_event=e.seq
    LEFT JOIN public.portal_delivery_checks d ON d.result_event=e.seq
    LEFT JOIN public.portal_delivery_answers a ON a.answer_event=e.seq
    LEFT JOIN public.portal_question_history() v ON v.event=e.seq
    LEFT JOIN public.portal_work_replies r ON r.event=e.seq
    WHERE NOT EXISTS (SELECT 1 FROM public.portal_delivery_checks x WHERE x.ready_event=e.seq AND x.result_event<>e.seq)
  UNION ALL
  SELECT q.id,s.task,CASE WHEN s.task='' THEN q.source ELSE 'maintenance' END,'stop',s.reason,s.explanation,s.seq,e.recorded_at,true
    FROM requests q CROSS JOIN LATERAL public.portal_work_stops(q.id,actor_issuer,actor_subject,actor_incarnation) s
    JOIN public.portal_work_events e ON e.seq=s.seq
    WHERE NOT EXISTS (SELECT 1 FROM public.portal_request_closures c WHERE c.request_id=q.id
      AND (s.task='' OR c.client_subject IS NOT NULL))
  UNION ALL
  SELECT q.id,'','progress',p.stage,'','',0,p.recorded_at,true FROM requests q
    JOIN public.portal_project_progress p ON p.request_id=q.id
  UNION ALL
  SELECT q.id,'','progress','update','',n.note,0,n.recorded_at,true FROM requests q
    JOIN public.portal_project_progress_notes n ON n.request_id=q.id
  UNION ALL
  SELECT q.id,'','progress','answer',a.outcome,a.details,0,a.received_at,true FROM requests q
    JOIN public.portal_project_progress_answers a ON a.request_id=q.id
  UNION ALL
  SELECT q.id,'','progress','answer',f.outcome,f.details,0,f.received_at,true FROM requests q
    JOIN public.portal_project_feedback f ON f.request_id=q.id
  UNION ALL
  SELECT q.id,'','progress','answered','','',0,f.handled_at,true FROM requests q
    JOIN public.portal_feedback_follow_ups f ON f.request_id=q.id
  UNION ALL
  SELECT q.id,'',q.source,CASE WHEN p.paused THEN 'hold' ELSE 'continue' END,'','',p.seq,p.recorded_at,true
    FROM requests q JOIN public.portal_work_pauses p ON (p.request_id IS NULL OR p.request_id=q.project)
      AND (p.client_id IS NULL OR p.client_id=q.client_id) AND p.recorded_at>=q.submitted_at
    WHERE q.id=q.project OR item=q.id
), activity AS (
  -- The overview needs the last state per item, its open question and
  -- recent deliveries. Keep the complete sequence only on the timeline.
  SELECT e.*,row_number() OVER (PARTITION BY e.id,e.task,e.source,e.human,
    CASE WHEN e.kind IN ('update','hold','continue') THEN 'time'
         WHEN e.kind='stop' THEN 'stop'
         WHEN e.kind IN ('delivered','partial','finished','delivery-live','delivery-confirmed') THEN 'result' ELSE 'work' END
    ORDER BY e.happened DESC,e.seq DESC) AS position
  FROM events e WHERE e.happened<=statement_timestamp()
    AND (item<>'' OR NOT e.human OR e.kind IN ('stop','delivery-confirmed','delivery-problem','question-reply',
      'question-referred','resumed','refused','revoked','finished','delivered','partial','held'))
)
SELECT q.project,q.id,coalesce(b.title,q.title),coalesce(a.task,q.title),q.customer,e.task,
  e.source,e.kind,e.reason,e.detail,e.seq,e.happened,q.paused,coalesce(d.summary_da,''),coalesce(d.url,''),e.human
FROM activity e JOIN requests q USING(id)
LEFT JOIN requests b ON b.id=q.project
LEFT JOIN public.portal_delivery_checks d ON d.result_event=e.seq AND d.reason='' AND e.kind IN ('delivery-review','delivery-live')
LEFT JOIN public.portal_maintenance_authorizations a ON (a.request_id,a.authorization_id)=(q.id,e.task)
WHERE item<>'' OR e.position=1
$$;
REVOKE ALL ON FUNCTION public.portal_agent_history(text,text,text,uuid) FROM PUBLIC;

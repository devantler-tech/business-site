-- cspell:words cntrl
-- One decision per held item. A rejection is terminal for this item. Only
-- the human sentence is visible to the customer, never the private note.
CREATE OR REPLACE FUNCTION public.portal_work_item_open(class text, project text, workspace text, task text)
RETURNS boolean LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
SELECT NOT EXISTS (SELECT 1 FROM public.portal_work_events e WHERE (e.request_id,e.client_id)=(project,workspace)
    AND e.authorization_id IS NOT DISTINCT FROM task AND e.customer_reply IS NOT NULL)
  AND public.portal_work_item_unfinished(class,project,workspace,task)
  AND NOT EXISTS (SELECT 1 FROM public.portal_request_closures c
    WHERE c.request_id=project AND c.client_id=workspace AND c.client_subject IS NOT NULL)
$$;

CREATE FUNCTION public.portal_work_stops(item text, actor_issuer text, actor_subject text, actor_incarnation uuid)
RETURNS TABLE(task text, seq bigint, reason text, explanation text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
SELECT coalesce(s.authorization_id::text,''),public.portal_work_latest_event(item,s.client_id,s.authorization_id),
  s.reason,coalesce(s.note,'')
FROM (
  SELECT DISTINCT ON (e.authorization_id) e.* FROM public.portal_work_events e
  WHERE e.request_id=item AND (e.kind IN ('held','ready','resumed','finished') OR e.customer_reply IS NOT NULL)
  ORDER BY e.authorization_id,e.seq DESC
) s
WHERE s.kind='held' AND (s.fence IS NOT NULL OR s.reviewer IS NOT NULL)
  AND s.reason NOT IN ('customer','hosting-price')
  AND EXISTS (SELECT 1 FROM public.portal_memberships m WHERE NOT m.revoked
    AND (m.issuer,m.subject,m.incarnation,m.role)=(actor_issuer,actor_subject,actor_incarnation,'operator'))
ORDER BY s.seq LIMIT 101
$$;
REVOKE ALL ON FUNCTION public.portal_work_stops(text,text,text,uuid) FROM PUBLIC;

CREATE FUNCTION public.portal_answer_work_stop(item text, actor_issuer text, actor_subject text, actor_incarnation uuid,
  task text, seen bigint, answer_key text, reply text)
RETURNS text LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
  workspace text := (SELECT q.client_id FROM public.portal_requests q WHERE q.id=item);
  result text;
BEGIN
  IF current_setting('transaction_isolation')<>'read committed' OR workspace IS NULL
    OR (reply IS NOT NULL AND (reply !~ '[^[:space:]]' OR reply ~ '[[:cntrl:]]' OR char_length(reply)>300)) THEN
    RETURN 'conflict';
  END IF;
  PERFORM 1 FROM public.portal_memberships m WHERE NOT m.revoked
    AND (m.issuer,m.subject,m.incarnation,m.role)=(actor_issuer,actor_subject,actor_incarnation,'operator') FOR SHARE;
  IF NOT FOUND THEN RETURN 'denied'; END IF;
  PERFORM public.portal_lock_work_slot(item,workspace,NULL,nullif(task,''));
  IF EXISTS (SELECT 1 FROM public.portal_work_events e WHERE (e.request_id,e.submission_key)=(item,answer_key)) THEN
    RETURN 'conflict';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM public.portal_work_stops(item,actor_issuer,actor_subject,actor_incarnation) s
    WHERE (s.task,s.seq)=($5,$6)) THEN RETURN 'conflict'; END IF;
  result := public.portal_record_work_event(item,nullif(task,''),actor_issuer,actor_subject,actor_incarnation,
    seen,answer_key,CASE WHEN reply IS NULL THEN 'resumed' ELSE 'declined' END,NULL,reply);
  IF result='recorded' AND reply IS NOT NULL THEN
    INSERT INTO public.portal_request_closures(request_id,client_id,operator_issuer,operator_subject)
    SELECT item,workspace,actor_issuer,actor_subject FROM public.portal_requests q WHERE q.id=item AND q.project_order_id IS NOT NULL
    ON CONFLICT DO NOTHING;
  END IF;
  RETURN result;
END;
$$;
REVOKE ALL ON FUNCTION public.portal_answer_work_stop(text,text,text,uuid,text,bigint,text,text) FROM PUBLIC;

CREATE FUNCTION public.portal_customer_work_reply(item text, actor_issuer text, actor_subject text, actor_incarnation uuid)
RETURNS TABLE(reply text, needs_pace boolean, is_task boolean)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
WITH owned AS (
  SELECT q.id,q.client_id FROM public.portal_requests q JOIN public.portal_memberships m ON m.client_id=q.client_id
  WHERE q.id=item AND NOT m.revoked AND (m.issuer,m.subject,m.incarnation,m.role)=(actor_issuer,actor_subject,actor_incarnation,'client')
)
SELECT e.customer_reply,false,e.authorization_id IS NOT NULL FROM owned q
JOIN public.portal_work_events e ON (e.request_id,e.client_id)=(q.id,q.client_id) WHERE e.customer_reply IS NOT NULL
UNION ALL
SELECT '',true,false FROM owned q
WHERE EXISTS (SELECT 1 FROM public.portal_reviewed_work(q.id,q.client_id,'feature'))
  AND NOT EXISTS (SELECT 1 FROM public.portal_pace_funding(q.id,q.client_id,clock_timestamp()))
$$;
REVOKE ALL ON FUNCTION public.portal_customer_work_reply(text,text,text,uuid) FROM PUBLIC;

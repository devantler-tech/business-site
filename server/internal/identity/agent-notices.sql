-- The earlier operator queue retains its keys and all existing checks. A day
-- marks only the rows reserved together, never a customer or message body.
ALTER TABLE public.portal_operator_mails ADD COLUMN batch_day date;

-- One receipt per work event or Copenhagen day. Removing a request removes
-- its event receipts. A day receipt survives removal of every event in it.
CREATE TABLE public.portal_agent_mails (
  work_event bigint UNIQUE REFERENCES public.portal_work_events(seq) ON DELETE CASCADE,
  digest_day date UNIQUE,
  batch_day date,
  state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','unconfirmed','sent')),
  failed_attempts smallint NOT NULL DEFAULT 0 CHECK (failed_attempts BETWEEN 0 AND 4),
  retry_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  CHECK (num_nonnulls(work_event,digest_day)=1)
);
REVOKE ALL ON public.portal_agent_mails FROM PUBLIC;

-- Only opaque event keys and the switches needed to deliver them leave
-- this reader. The original stop is the receipt key even if a later note
-- changes the form sequence. A checked release and its result count once.
CREATE FUNCTION public.portal_agent_notices()
RETURNS TABLE(request_id text,event_id bigint,at_time timestamptz,topic text,scope text,question bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
WITH events AS (
  SELECT e.request_id,e.seq,e.recorded_at,e.client_id,e.authorization_id,e.kind,e.reason,
    e.fence IS NOT NULL OR e.reviewer IS NOT NULL OR d.result_event IS NOT NULL AS agent,
    m.work_event IS NOT NULL OR e.recorded_at AT TIME ZONE 'Europe/Copenhagen'
      >= (statement_timestamp() AT TIME ZONE 'Europe/Copenhagen')::date - 1 + time '08:00' AS recent,
    CASE WHEN r.maintainer THEN 'referral'
         WHEN v.event IS NOT NULL OR r.event IS NOT NULL THEN 'conversation'
         WHEN d.result_event IS NOT NULL THEN 'delivery'
         ELSE 'question' END AS topic,
    CASE WHEN e.authorization_id IS NOT NULL THEN 'maintenance'
         WHEN q.project_order_id IS NULL THEN 'project'
         WHEN l.class='maintenance' THEN 'reported'
         ELSE 'linked' END AS scope
  FROM public.portal_work_events e
  JOIN public.portal_requests q ON (q.id,q.client_id)=(e.request_id,e.client_id)
  LEFT JOIN public.portal_agent_mails m ON m.work_event=e.seq
  LEFT JOIN public.portal_question_reviews v ON v.event=e.seq
  LEFT JOIN public.portal_work_replies r ON r.event=e.seq
  LEFT JOIN public.portal_delivery_checks d ON d.result_event=e.seq
  JOIN public.portal_work_events source ON source.seq=coalesce(r.question,d.ready_event,e.seq)
  LEFT JOIN public.portal_work_leases l ON l.fence=source.fence
  WHERE (m.state='queued' OR m.work_event IS NULL)
    AND (e.kind='held' OR e.fence IS NOT NULL OR e.reviewer IS NOT NULL OR d.result_event IS NOT NULL)
    AND NOT EXISTS (SELECT 1 FROM public.portal_delivery_checks c WHERE c.ready_event=e.seq AND c.result_event<>e.seq)
    AND NOT EXISTS (SELECT 1 FROM public.portal_workspace_settings s WHERE s.workspace_id=e.client_id AND s.closed_at IS NOT NULL)
    AND NOT EXISTS (SELECT 1 FROM public.portal_request_closures c WHERE c.request_id=e.request_id AND c.client_subject IS NOT NULL)
    AND NOT EXISTS (SELECT 1 FROM public.portal_orders o JOIN public.portal_order_withdrawals w ON w.order_id=o.id
      WHERE o.client_id=q.client_id AND (o.request_id=q.id OR o.id=q.project_order_id))
), decisions AS (
  SELECT e.*,CASE WHEN e.kind='held' AND e.reason NOT IN ('customer','hosting-price')
    AND NOT EXISTS (SELECT 1 FROM public.portal_request_closures c WHERE c.request_id=e.request_id
      AND e.scope NOT IN ('maintenance','reported'))
    AND NOT EXISTS (SELECT 1 FROM public.portal_orders o JOIN public.portal_order_completions c ON c.order_id=o.id
      WHERE o.request_id=e.request_id AND e.scope='project')
    AND CASE WHEN e.topic='question' THEN e.agent AND NOT EXISTS (
      SELECT 1 FROM public.portal_work_events a WHERE a.request_id=e.request_id
      AND a.authorization_id IS NOT DISTINCT FROM e.authorization_id AND a.seq>e.seq
      AND (a.kind IN ('held','ready','resumed','finished') OR a.customer_reply IS NOT NULL))
    ELSE e.seq=public.portal_work_latest_event(e.request_id,e.client_id,e.authorization_id) END
    THEN public.portal_work_latest_event(e.request_id,e.client_id,e.authorization_id) END AS pending
  FROM events e
)
-- An outstanding decision never expires. The reporting window applies only
-- to routine agent activity. A customer referral is only an immediate alert.
SELECT e.request_id,e.seq,e.recorded_at,e.topic,e.scope,e.pending
FROM decisions e WHERE e.pending IS NOT NULL OR (e.agent AND e.recent)
$$;
REVOKE ALL ON FUNCTION public.portal_agent_notices() FROM PUBLIC;

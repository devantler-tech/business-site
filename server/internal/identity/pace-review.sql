-- An operator receives the comparison and hold reason for this open feature
-- only. The reader returns no notes or worker identity.
CREATE FUNCTION public.portal_pace_review_state(
  feature text, actor_issuer text, actor_subject text, actor_incarnation uuid
) RETURNS TABLE(revision bigint, kind text, reason text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
SELECT public.portal_work_latest_event(f.id,f.client_id,NULL),coalesce(e.kind,''),coalesce(e.reason,'')
FROM public.portal_requests f
LEFT JOIN LATERAL (
  SELECT d.kind,d.reason FROM public.portal_work_events d
  WHERE (d.request_id,d.client_id)=(f.id,f.client_id) AND d.authorization_id IS NULL
    AND d.kind IN ('held','resumed','ready','finished')
  ORDER BY d.seq DESC LIMIT 1
) e ON true
WHERE f.id=feature AND f.project_order_id IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM public.portal_request_closures c WHERE (c.request_id,c.client_id)=(f.id,f.client_id))
  AND NOT EXISTS (SELECT 1 FROM public.portal_workspace_settings s WHERE s.workspace_id=f.client_id AND s.closed_at IS NOT NULL)
  AND EXISTS (
    SELECT 1 FROM public.portal_memberships m
    WHERE (m.incarnation,m.issuer,m.subject,m.role)=(actor_incarnation,actor_issuer,actor_subject,'operator') AND NOT m.revoked
  )
$$;
REVOKE ALL ON FUNCTION public.portal_pace_review_state(text,text,text,uuid) FROM PUBLIC;

-- Only legal or technology review can be opened or lifted here. A customer
-- approval hold, a ready handoff and a finished request keep their own rules.
CREATE FUNCTION public.portal_record_pace_review(
  feature text, actor_issuer text, actor_subject text, actor_incarnation uuid,
  seen bigint, event_key text, decision text, review_reason text
) RETURNS text LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
  workspace text;
  state record;
  result text;
  at timestamptz;
  release_error text;
BEGIN
  IF NOT coalesce((decision='held' AND review_reason IN ('legal','technology'))
    OR (decision='resumed' AND review_reason IS NULL),false) THEN RETURN 'conflict'; END IF;
  PERFORM 1 FROM public.portal_memberships m
    WHERE (m.incarnation,m.issuer,m.subject,m.role)=(actor_incarnation,actor_issuer,actor_subject,'operator') AND NOT m.revoked FOR SHARE;
  IF NOT FOUND THEN RETURN 'denied'; END IF;
  SELECT f.client_id INTO workspace FROM public.portal_requests f WHERE f.id=feature AND f.project_order_id IS NOT NULL;
  IF NOT FOUND THEN RETURN 'missing'; END IF;
  PERFORM public.portal_lock_work_slot(feature,workspace,NULL,NULL);
  SELECT * INTO state FROM public.portal_pace_review_state(feature,actor_issuer,actor_subject,actor_incarnation);
  IF NOT FOUND THEN RETURN 'missing'; END IF;
  IF EXISTS (SELECT 1 FROM public.portal_work_events e WHERE (e.request_id,e.submission_key)=(feature,event_key)) THEN
    RETURN public.portal_record_work_event(feature,NULL,actor_issuer,actor_subject,actor_incarnation,seen,event_key,decision,review_reason,NULL);
  END IF;
  IF seen IS DISTINCT FROM state.revision
    OR (decision='held' AND state.kind NOT IN ('','resumed'))
    OR (decision='resumed' AND (state.kind<>'held' OR state.reason NOT IN ('legal','technology'))) THEN
    RETURN 'conflict';
  END IF;
  result := public.portal_record_work_event(feature,NULL,actor_issuer,actor_subject,actor_incarnation,seen,event_key,decision,review_reason,NULL);
  IF result='recorded' AND decision='held' THEN
    at := clock_timestamp();
    BEGIN
      UPDATE public.portal_work_leases l SET released_at=at
      WHERE (l.request_id,l.client_id,l.class)=(feature,workspace,'pace')
        AND l.released_at IS NULL AND at<l.expires_at;
    EXCEPTION WHEN object_not_in_prerequisite_state THEN
      GET STACKED DIAGNOSTICS release_error = MESSAGE_TEXT;
      -- The release guard takes its own timestamp. A lease that expired
      -- after the UPDATE selected it no longer needs to be released.
      IF release_error IS DISTINCT FROM 'software lease is no longer active' OR EXISTS (
        SELECT 1 FROM public.portal_work_leases l
        WHERE (l.request_id,l.client_id,l.class)=(feature,workspace,'pace')
          AND l.released_at IS NULL AND clock_timestamp()<l.expires_at
      ) THEN RAISE; END IF;
    END;
  END IF;
  RETURN result;
END;
$$;
REVOKE ALL ON FUNCTION public.portal_record_pace_review(text,text,text,uuid,bigint,text,text,text) FROM PUBLIC;

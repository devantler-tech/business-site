-- An independent decision at each scope. An empty pair means all work.
-- Project and customer records leave with the corresponding retained data.
CREATE TABLE public.portal_work_pauses (
  seq bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  request_id text,
  client_id text,
  -- Some legacy invitations have no workspace row. Anchor customer retention
  -- to the immutable project request, removed by the same workspace purge.
  customer_record text,
  paused boolean NOT NULL,
  recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  operator_incarnation uuid NOT NULL,
  submission_key text UNIQUE NOT NULL CHECK (submission_key ~ '^[A-Z2-7]{26}$'),
  CHECK (num_nonnulls(request_id,customer_record)=num_nonnulls(client_id)),
  FOREIGN KEY(customer_record,client_id) REFERENCES public.portal_requests(id,client_id) ON DELETE CASCADE,
  FOREIGN KEY(request_id,client_id) REFERENCES public.portal_requests(id,client_id) ON DELETE CASCADE
);
REVOKE ALL ON public.portal_work_pauses FROM PUBLIC;
CREATE INDEX portal_work_pauses_latest ON public.portal_work_pauses(coalesce(client_id,''),coalesce(request_id,''),seq DESC);
CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed
  AFTER INSERT OR UPDATE OR DELETE ON public.portal_work_pauses DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION public.portal_record_work_queue_revision();

-- A linked request belongs to its original project, even when a different
-- order pays for Pace. Later requests inherit the same customer and global holds.
CREATE FUNCTION public.portal_work_pause_scopes(item text, workspace text)
RETURNS TABLE(scope text, project text, client text, seq bigint, paused boolean)
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
SELECT s.scope,s.project,s.client,coalesce(p.seq,0),coalesce(p.paused,false)
FROM public.portal_requests q
LEFT JOIN public.portal_orders o ON (o.id,o.client_id)=(q.project_order_id,q.client_id)
CROSS JOIN LATERAL (VALUES
  ('project',coalesce(o.request_id,q.id),q.client_id),('customer',NULL,q.client_id),('all',NULL,NULL)
) s(scope,project,client)
LEFT JOIN LATERAL (
  SELECT a.seq,a.paused FROM public.portal_work_pauses a
  WHERE coalesce(a.client_id,'')=coalesce(s.client,'') AND coalesce(a.request_id,'')=coalesce(s.project,'')
  ORDER BY a.seq DESC LIMIT 1
) p ON true
WHERE (q.id,q.client_id)=(item,workspace)
  AND (q.project_order_id IS NOT NULL OR EXISTS (SELECT 1 FROM public.portal_orders b
    WHERE (b.request_id,b.client_id)=(q.id,q.client_id) AND b.appointment_reservation_id IS NULL)
    OR EXISTS (SELECT 1 FROM public.portal_maintenance_authorizations a
      WHERE (a.request_id,a.client_id)=(q.id,q.client_id)))
$$;
REVOKE ALL ON FUNCTION public.portal_work_pause_scopes(text,text) FROM PUBLIC;

CREATE FUNCTION public.portal_work_paused(project text, workspace text)
RETURNS boolean LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
SELECT EXISTS (SELECT 1 FROM public.portal_work_pause_scopes(project,workspace) s WHERE s.paused)
$$;
REVOKE ALL ON FUNCTION public.portal_work_paused(text,text) FROM PUBLIC;

CREATE FUNCTION public.portal_work_pause_state(item text, actor_issuer text, actor_subject text, actor_incarnation uuid)
RETURNS TABLE(scope text,seq bigint,paused boolean)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
SELECT s.scope,s.seq,s.paused
FROM (
  SELECT a.scope,a.seq,a.paused
  FROM public.portal_requests q CROSS JOIN LATERAL public.portal_work_pause_scopes(q.id,q.client_id) a
  WHERE q.id=item
  UNION ALL
  (SELECT 'all',p.seq,p.paused FROM public.portal_work_pauses p
    WHERE item='' AND p.client_id IS NULL ORDER BY p.seq DESC LIMIT 1)
) s
WHERE (item<>'' OR s.paused)
  AND EXISTS (SELECT 1 FROM public.portal_memberships m WHERE NOT m.revoked
    AND (m.issuer,m.subject,m.incarnation,m.role)=(actor_issuer,actor_subject,actor_incarnation,'operator'))
ORDER BY CASE s.scope WHEN 'project' THEN 1 WHEN 'customer' THEN 2 ELSE 3 END
$$;
REVOKE ALL ON FUNCTION public.portal_work_pause_state(text,text,text,uuid) FROM PUBLIC;

-- The client receives one bit. Other scopes, operators and dates stay private.
CREATE FUNCTION public.portal_customer_work_paused(item text, actor_issuer text, actor_subject text, actor_incarnation uuid)
RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
SELECT EXISTS (
  SELECT 1 FROM public.portal_requests q JOIN public.portal_memberships m ON m.client_id=q.client_id
  WHERE q.id=item AND NOT m.revoked AND (m.issuer,m.subject,m.incarnation,m.role)=(actor_issuer,actor_subject,actor_incarnation,'client')
    AND public.portal_work_paused(q.id,q.client_id))
$$;
REVOKE ALL ON FUNCTION public.portal_customer_work_paused(text,text,text,uuid) FROM PUBLIC;

CREATE FUNCTION public.portal_set_work_pause(item text, actor_issuer text, actor_subject text, actor_incarnation uuid,
  area text, seen bigint, decision_key text, pause boolean)
RETURNS text LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
  workspace text;
  root text;
  state record;
BEGIN
  IF current_setting('transaction_isolation')<>'read committed' OR decision_key IS NULL
    OR decision_key !~ '^[A-Z2-7]{26}$' OR pause IS NULL THEN RETURN 'conflict'; END IF;
  PERFORM 1 FROM public.portal_memberships m
  WHERE m.role='operator' AND NOT m.revoked
    AND (m.issuer,m.subject,m.incarnation)=(actor_issuer,actor_subject,actor_incarnation) FOR SHARE;
  IF NOT FOUND THEN RETURN 'denied'; END IF;
  -- An all-customer hold can outlive every project. Only lift it from Overview.
  IF item='' AND area='all' AND NOT pause THEN
    PERFORM public.portal_lock_work_slot(NULL,NULL,NULL,NULL);
    SELECT NULL::text AS project,NULL::text AS client,s.seq,s.paused INTO state
      FROM public.portal_work_pause_state(item,actor_issuer,actor_subject,actor_incarnation) s;
  ELSE
    SELECT q.client_id,coalesce(o.request_id,q.id) INTO workspace,root FROM public.portal_requests q
      LEFT JOIN public.portal_orders o ON (o.id,o.client_id)=(q.project_order_id,q.client_id) WHERE q.id=item;
    IF NOT FOUND THEN RETURN 'missing'; END IF;
    PERFORM public.portal_lock_work_slot(root,workspace,NULL,NULL);
    SELECT * INTO state FROM public.portal_work_pause_scopes(item,workspace) s WHERE s.scope=area;
  END IF;
  IF NOT FOUND OR state.seq IS DISTINCT FROM seen OR state.paused=pause THEN RETURN 'conflict'; END IF;
  INSERT INTO public.portal_work_pauses(request_id,client_id,customer_record,paused,operator_incarnation,submission_key)
  VALUES(state.project,state.client,CASE WHEN area='customer' THEN root END,pause,actor_incarnation,decision_key) ON CONFLICT DO NOTHING;
  IF NOT FOUND THEN RETURN 'conflict'; END IF;
  IF pause THEN
    BEGIN
      UPDATE public.portal_work_leases l SET released_at=clock_timestamp()
      WHERE l.released_at IS NULL AND l.expires_at>clock_timestamp() AND public.portal_work_paused(l.request_id,l.client_id);
    EXCEPTION WHEN object_not_in_prerequisite_state THEN
      -- The release trigger timestamps again. Only an expiry in between is harmless.
      IF SQLERRM<>'software lease is no longer active' OR EXISTS (
        SELECT 1 FROM public.portal_work_leases l WHERE l.released_at IS NULL AND l.expires_at>clock_timestamp()
      ) THEN RAISE; END IF;
    END;
  END IF;
  RETURN 'recorded';
END;
$$;
REVOKE ALL ON FUNCTION public.portal_set_work_pause(text,text,text,uuid,text,bigint,text,boolean) FROM PUBLIC;

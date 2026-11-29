-- The calls of the client-work queue (#661, ADR 0032). The web login executes them
-- and still reads and writes no lease and no event itself. Each writing call takes
-- its locks in one order: the evidence its rows refer to, the slot, its lease, and
-- the queue revision last. It answers with one word and changes nothing unless that
-- word is 'recorded'.

-- The repository a window was claimed for. A turn never moves to another one.
ALTER TABLE public.portal_work_leases
  ADD COLUMN repository text CHECK (repository ~ '^devantler-tech/[a-z0-9][a-z0-9._-]{0,99}$');

CREATE FUNCTION public.portal_work_repository(project text, workspace text) RETURNS text
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
SELECT t.repository FROM public.portal_work_targets t WHERE (t.request_id,t.client_id)=(project,workspace) ORDER BY t.seq DESC LIMIT 1
$$;
REVOKE ALL ON FUNCTION public.portal_work_repository(text,text) FROM PUBLIC;

-- What a caller must have seen before it may add to an item's history.
CREATE FUNCTION public.portal_work_latest_event(project text, workspace text, fix text) RETURNS bigint
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
SELECT coalesce(max(e.seq),0) FROM public.portal_work_events e
WHERE (e.request_id,e.client_id)=(project,workspace) AND e.authorization_id IS NOT DISTINCT FROM fix
$$;
REVOKE ALL ON FUNCTION public.portal_work_latest_event(text,text,text) FROM PUBLIC;

-- A turn is at most four hours. The pace authority ends a pace's turn sooner, with
-- the rest of its allowance, once an allowance is enforced. That belongs here.
CREATE FUNCTION public.portal_work_turn_end(class text, workspace text, began timestamptz) RETURNS timestamptz
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
SELECT began+interval '4 hours'
$$;
REVOKE ALL ON FUNCTION public.portal_work_turn_end(text,text,timestamptz) FROM PUBLIC;

-- A window is at most thirty minutes and ends with its turn and with its authority.
CREATE FUNCTION public.portal_work_window_end(
  class text, project text, workspace text, approval text, fix text, began timestamptz, at timestamptz
) RETURNS timestamptz
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
SELECT least(at+interval '30 minutes',public.portal_work_turn_end(class,workspace,began),
  (SELECT a.expires_at FROM public.portal_work_approvals a WHERE (a.id,a.request_id,a.client_id)=(approval,project,workspace)),
  (SELECT r.ends_at FROM public.portal_maintenance_authorizations d
    JOIN public.portal_hosting_period_revisions r USING (request_id,client_id,period_id,revision)
    WHERE (d.request_id,d.client_id,d.authorization_id)=(project,workspace,fix)))
$$;
REVOKE ALL ON FUNCTION public.portal_work_window_end(text,text,text,text,text,timestamptz,timestamptz) FROM PUBLIC;

-- Every writing call starts here. A lease and an event refer to these rows, and the
-- check of that reference locks them. Locking them first, in the order a purge
-- deletes them, leaves nothing but the lease and the revision to wait for once the
-- slot is held.
CREATE FUNCTION public.portal_lock_work_slot(project text, workspace text, approval text, fix text) RETURNS bigint
LANGUAGE plpgsql SET search_path=pg_catalog,pg_temp AS $$
DECLARE
  issued bigint;
BEGIN
  PERFORM 1 FROM public.portal_work_approvals a WHERE (a.id,a.request_id,a.client_id)=(approval,project,workspace) FOR KEY SHARE;
  PERFORM 1 FROM public.portal_maintenance_authorizations d
    WHERE (d.request_id,d.client_id,d.authorization_id)=(project,workspace,fix) FOR KEY SHARE;
  PERFORM 1 FROM public.portal_requests q WHERE (q.id,q.client_id)=(project,workspace) FOR KEY SHARE;
  SELECT s.issued_fence INTO issued FROM public.portal_work_lease_slot s WHERE s.singleton FOR UPDATE;
  IF NOT FOUND THEN
    RAISE EXCEPTION 'software lease slot is unavailable' USING ERRCODE='55000';
  END IF;
  RETURN issued;
END;
$$;
REVOKE ALL ON FUNCTION public.portal_lock_work_slot(text,text,text,text) FROM PUBLIC;

-- The facts of every item that may be worked on, at one instant. They place an item
-- and grant nothing. A fix whose periods are inconsistent is listed as unavailable,
-- so that its reader fails instead of passing it over. Without a fence, a window is
-- still open, and no claim may follow from this reading. A class that the caller does
-- not serve is not listed and takes no place. Readers refuse 201 rows.
CREATE FUNCTION public.portal_work_candidates(served text[])
RETURNS TABLE(class text, request_id text, client_id text, authorization_id text, state text, sent_at timestamptz, approved_at timestamptz,
  resumed_at timestamptz, turn_ended_at timestamptz, observed_at timestamptz, queue_revision bigint, issued_fence bigint)
LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
WITH clock AS MATERIALIZED (SELECT clock_timestamp() AS at),
judged AS MATERIALIZED (
  SELECT clock.at,(SELECT r.revision FROM public.portal_work_queue_revision r WHERE r.singleton) AS revision,
    (SELECT s.issued_fence FROM public.portal_work_lease_slot s WHERE s.singleton AND NOT EXISTS (
      SELECT 1 FROM public.portal_work_leases l WHERE clock.at<coalesce(l.released_at,l.expires_at))) AS fence
  FROM clock
),
items AS (
  SELECT 'project' AS class,q.id AS request_id,q.client_id,NULL::text AS authorization_id,'valid' AS state,q.submitted_at AS sent_at,
    (SELECT min(first.decided_at) FROM public.portal_work_approvals first WHERE (first.request_id,first.client_id)=(q.id,q.client_id)) AS approved_at
  FROM judged CROSS JOIN public.portal_work_current c
  JOIN public.portal_work_approvals a ON (a.id,a.request_id,a.client_id)=(c.approval_id,c.request_id,c.client_id)
  JOIN public.portal_requests q ON (q.id,q.client_id)=(c.request_id,c.client_id)
  WHERE judged.at<a.expires_at AND NOT EXISTS (SELECT 1 FROM public.portal_work_revocations r WHERE r.approval_id=a.id)
  UNION ALL
  SELECT 'maintenance',d.request_id,d.client_id,d.authorization_id::text,
    public.portal_maintenance_authority(d.request_id,d.client_id,d.period_id,d.revision,d.operator_incarnation,judged.at),d.recorded_at,NULL
  FROM judged CROSS JOIN public.portal_maintenance_authorizations d
  WHERE NOT EXISTS (SELECT 1 FROM public.portal_maintenance_revocations v
    WHERE (v.request_id,v.client_id,v.authorization_id)=(d.request_id,d.client_id,d.authorization_id))
)
SELECT i.class,i.request_id,i.client_id,i.authorization_id,i.state,i.sent_at,i.approved_at,
  (SELECT max(e.recorded_at) FROM public.portal_work_events e WHERE (e.request_id,e.client_id)=(i.request_id,i.client_id)
    AND e.authorization_id IS NOT DISTINCT FROM i.authorization_id AND e.kind='resumed'),
  (SELECT max(least(coalesce(l.released_at,l.expires_at),judged.at)) FROM public.portal_work_leases l
    WHERE (l.request_id,l.client_id)=(i.request_id,i.client_id) AND l.authorization_id IS NOT DISTINCT FROM i.authorization_id),
  judged.at,judged.revision,judged.fence
FROM judged CROSS JOIN items i
WHERE i.class=ANY(served) AND i.state IS DISTINCT FROM 'absent' AND i.state IS DISTINCT FROM 'paused'
  AND public.portal_work_item_open(i.class,i.request_id,i.client_id,i.authorization_id) IS NOT FALSE
  AND public.portal_work_repository(i.request_id,i.client_id) IS NOT NULL
LIMIT 201
$$;
REVOKE ALL ON FUNCTION public.portal_work_candidates(text[]) FROM PUBLIC;

-- Takes the slot for one item that the caller selected from the facts above, at that
-- revision and that fence. Without an item it only answers for the key and the slot:
-- 'recorded' repeats the key's own claim while that window is open, and 'idle' means
-- that nothing stands in the way of a selection. 'stale' asks for a new selection.
CREATE FUNCTION public.portal_claim_work(
  worker text, claim_key text, work_class text, project text, fix text, approval text, approval_generation bigint,
  observed_revision bigint, observed_fence bigint
) RETURNS text
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
  workspace text := (SELECT q.client_id FROM public.portal_requests q WHERE q.id=project);
  issued bigint;
  at timestamptz;
  saved public.portal_work_leases;
  target text;
BEGIN
  IF current_setting('transaction_isolation')<>'read committed'
    OR NOT coalesce(worker ~ '^[0-9a-f]{64}$' AND claim_key ~ '^[A-Z2-7]{26}$',false) THEN RETURN 'conflict'; END IF;
  -- Each statement below reads what was committed before the slot was taken.
  issued := public.portal_lock_work_slot(project,workspace,approval,fix);
  at := clock_timestamp();
  SELECT l.* INTO saved FROM public.portal_work_leases l WHERE (l.actor_key,l.submission_key)=(worker,claim_key);
  IF FOUND THEN
    RETURN CASE WHEN saved.turn<>saved.fence THEN 'changed' WHEN at<coalesce(saved.released_at,saved.expires_at) THEN 'recorded' ELSE 'lost' END;
  END IF;
  IF EXISTS (SELECT 1 FROM public.portal_work_leases l WHERE at<coalesce(l.released_at,l.expires_at)) THEN RETURN 'busy'; END IF;
  IF work_class IS NULL THEN RETURN 'idle'; END IF;

  -- No fence was issued since the facts were read, so no item has had a turn meanwhile.
  IF issued IS DISTINCT FROM observed_fence THEN RETURN 'stale'; END IF;
  target := public.portal_work_repository(project,workspace);
  IF target IS NULL THEN RETURN 'stale'; END IF;
  BEGIN
    INSERT INTO public.portal_work_leases(class,request_id,client_id,approval_id,approval_generation,authorization_id,repository,
      queue_revision,actor_key,submission_key,expires_at)
    VALUES(work_class,project,workspace,approval,approval_generation,fix,target,observed_revision,worker,claim_key,
      public.portal_work_window_end(work_class,project,workspace,approval,fix,at,at));
  EXCEPTION WHEN object_not_in_prerequisite_state THEN
    -- The window's own triggers keep the revision locked to commit, so every fact read
    -- under it, about this item and about each item passed over, is still true. They
    -- refuse another revision, and an authority that the clock has ended since.
    RETURN 'stale';
  END;
  RETURN 'recorded';
END;
$$;
REVOKE ALL ON FUNCTION public.portal_claim_work(text,text,text,text,text,text,bigint,bigint,bigint) FROM PUBLIC;

-- Releases the caller's window and takes the next one of the same turn, for the same
-- item, authority and repository. Nothing but the lease itself names them. The caller
-- repeats its class's own readers first, under the revision it passes.
CREATE FUNCTION public.portal_renew_work(
  worker text, held_fence bigint, renewal_key text, seen bigint, renewal_note text, observed_revision bigint
) RETURNS text
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
  held public.portal_work_leases;
  saved public.portal_work_leases;
  began timestamptz;
  at timestamptz;
BEGIN
  IF current_setting('transaction_isolation')<>'read committed' THEN RETURN 'conflict'; END IF;
  SELECT l.* INTO held FROM public.portal_work_leases l WHERE (l.fence,l.actor_key)=(held_fence,worker);
  PERFORM public.portal_lock_work_slot(held.request_id,held.client_id,held.approval_id,held.authorization_id);
  SELECT l.* INTO held FROM public.portal_work_leases l WHERE (l.fence,l.actor_key)=(held_fence,worker) FOR UPDATE;
  at := clock_timestamp();
  SELECT l.* INTO saved FROM public.portal_work_leases l WHERE (l.actor_key,l.submission_key)=(worker,renewal_key);
  IF FOUND THEN
    -- Nothing else can take a fence while a window is open, so its renewal has the next.
    RETURN CASE WHEN saved.turn=saved.fence OR saved.fence<>held_fence+1 OR renewal_note IS DISTINCT FROM (
        SELECT e.note FROM public.portal_work_events e WHERE (e.request_id,e.submission_key)=(saved.request_id,renewal_key)) THEN 'changed'
      WHEN at<coalesce(saved.released_at,saved.expires_at) THEN 'recorded' ELSE 'lost' END;
  END IF;
  IF at>=coalesce(held.released_at,held.expires_at) THEN RETURN 'lost'; END IF;
  -- The turn is the one that this item, this worker and no other began. A window that
  -- the caller never had belongs to none.
  SELECT l.acquired_at INTO began FROM public.portal_work_leases l
    WHERE (l.fence,l.turn,l.actor_key,l.class,l.request_id,l.client_id)=(held.turn,held.turn,worker,held.class,held.request_id,held.client_id)
      AND l.authorization_id IS NOT DISTINCT FROM held.authorization_id;
  IF NOT FOUND THEN RETURN 'lost'; END IF;
  IF at>=public.portal_work_turn_end(held.class,held.client_id,began) THEN RETURN 'turn-ended'; END IF;
  IF NOT public.portal_lock_work_queue_revision(observed_revision) THEN RETURN 'stale'; END IF;
  IF public.portal_work_item_open(held.class,held.request_id,held.client_id,held.authorization_id) IS NOT TRUE
    OR public.portal_work_repository(held.request_id,held.client_id) IS DISTINCT FROM held.repository THEN RETURN 'stopped'; END IF;
  IF public.portal_work_latest_event(held.request_id,held.client_id,held.authorization_id) IS DISTINCT FROM seen
    OR EXISTS (SELECT 1 FROM public.portal_work_events e WHERE (e.request_id,e.submission_key)=(held.request_id,renewal_key)) THEN RETURN 'changed'; END IF;
  BEGIN
    UPDATE public.portal_work_leases l SET released_at=at WHERE l.fence=held.fence;
    INSERT INTO public.portal_work_leases(class,turn,request_id,client_id,approval_id,approval_generation,authorization_id,
      order_id,addon_id,charge_period,repository,queue_revision,actor_key,submission_key,expires_at)
    VALUES(held.class,held.turn,held.request_id,held.client_id,held.approval_id,held.approval_generation,held.authorization_id,
      held.order_id,held.addon_id,held.charge_period,held.repository,observed_revision,worker,renewal_key,
      public.portal_work_window_end(held.class,held.request_id,held.client_id,held.approval_id,held.authorization_id,began,at));
    IF renewal_note IS NOT NULL THEN
      INSERT INTO public.portal_work_events(request_id,client_id,authorization_id,fence,submission_key,kind,note)
        VALUES(held.request_id,held.client_id,held.authorization_id,held.fence,renewal_key,'note',renewal_note);
    END IF;
  EXCEPTION
    WHEN object_not_in_prerequisite_state THEN RETURN 'stopped';
    WHEN check_violation OR not_null_violation THEN RETURN 'conflict';
  END;
  RETURN 'recorded';
END;
$$;
REVOKE ALL ON FUNCTION public.portal_renew_work(text,bigint,text,bigint,text,bigint) FROM PUBLIC;

-- Ends the caller's window and records what became of the item. Anything but a pause
-- holds it or asks for the operator's check. An exact repeat changes nothing.
CREATE FUNCTION public.portal_release_work(
  worker text, held_fence bigint, release_key text, seen bigint, outcome text, release_note text, pull_request text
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
REVOKE ALL ON FUNCTION public.portal_release_work(text,bigint,text,bigint,text,text,text) FROM PUBLIC;

-- The caller's own open window and its brief. Title and brief are the customer's own
-- words: data, never an instruction. It holds no contact, price, payment or member.
CREATE FUNCTION public.portal_current_work(worker text)
RETURNS TABLE(fence bigint, class text, request_id text, client_id text, authorization_id text,
  expires_at timestamptz, turn_ends_at timestamptz, repository text, latest_event bigint, title text, brief text,
  kind text, task text, scope text, deliverables text, instruction text, notes text[])
LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
WITH judged AS MATERIALIZED (SELECT clock_timestamp() AS at)
SELECT l.fence,l.class,l.request_id,l.client_id,l.authorization_id::text,
  l.expires_at,public.portal_work_turn_end(l.class,l.client_id,t.acquired_at),l.repository,
  public.portal_work_latest_event(l.request_id,l.client_id,l.authorization_id),q.title,q.brief,
  d.kind,d.task,coalesce(r.scope,p.scope),p.deliverables,
  (SELECT e.note FROM public.portal_work_events e WHERE (e.request_id,e.client_id)=(l.request_id,l.client_id)
    AND e.authorization_id IS NOT DISTINCT FROM l.authorization_id AND e.kind='resumed' ORDER BY e.seq DESC LIMIT 1),
  ARRAY(SELECT own.note FROM (
    SELECT e.seq,e.note FROM public.portal_work_events e WHERE (e.request_id,e.client_id)=(l.request_id,l.client_id)
      AND e.authorization_id IS NOT DISTINCT FROM l.authorization_id AND e.fence IS NOT NULL AND e.note IS NOT NULL
    ORDER BY e.seq DESC LIMIT 20) own ORDER BY own.seq)
FROM judged CROSS JOIN public.portal_work_leases l
JOIN public.portal_work_leases t ON t.fence=l.turn
JOIN public.portal_requests q ON (q.id,q.client_id)=(l.request_id,l.client_id)
LEFT JOIN public.portal_work_approvals a ON (a.id,a.request_id,a.client_id)=(l.approval_id,l.request_id,l.client_id)
LEFT JOIN public.portal_proposals p ON (p.request_id,p.client_id,p.version)=(a.request_id,a.client_id,a.proposal_version)
LEFT JOIN public.portal_maintenance_authorizations d
  ON (d.request_id,d.client_id,d.authorization_id)=(l.request_id,l.client_id,l.authorization_id)
LEFT JOIN public.portal_hosting_period_revisions r
  ON (r.request_id,r.client_id,r.period_id,r.revision)=(d.request_id,d.client_id,d.period_id,d.revision)
WHERE l.actor_key=worker AND judged.at<coalesce(l.released_at,l.expires_at)
$$;
REVOKE ALL ON FUNCTION public.portal_current_work(text) FROM PUBLIC;

-- Worked time of one Copenhagen month, in microseconds. A window that was never
-- released counts in full, and one that crosses midnight of the 1st counts in both.
CREATE FUNCTION public.portal_work_time(month text) RETURNS TABLE(client_id text, class text, worked bigint)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
  at timestamptz := clock_timestamp();
  starts timestamptz;
  ends timestamptz;
BEGIN
  -- An unreadable month is an error, never a month without work.
  IF NOT coalesce(month ~ '^[0-9]{4}-(0[1-9]|1[0-2])$',false) THEN
    RAISE EXCEPTION 'worked month is malformed' USING ERRCODE='22023';
  END IF;
  starts := (month||'-01')::timestamp AT TIME ZONE 'Europe/Copenhagen';
  ends := ((month||'-01')::timestamp+interval '1 month') AT TIME ZONE 'Europe/Copenhagen';
  RETURN QUERY SELECT w.client_id,w.class,(sum(extract(epoch FROM w.until-w.since))*1000000)::bigint
    FROM (SELECT l.client_id,l.class,greatest(l.acquired_at,starts) AS since,least(coalesce(l.released_at,l.expires_at),at,ends) AS until
      FROM public.portal_work_leases l) w
    WHERE w.since<w.until GROUP BY w.client_id,w.class;
END;
$$;
REVOKE ALL ON FUNCTION public.portal_work_time(text) FROM PUBLIC;

-- What the operator decides about one item, and the only way to resume or finish it.
-- The operator's own current membership is checked here, and the caller names the
-- latest event that it showed.
CREATE FUNCTION public.portal_record_work_event(
  project text, fix text, actor_issuer text, actor_subject text, actor_incarnation uuid,
  seen bigint, event_key text, event_kind text, event_reason text, event_note text
) RETURNS text
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
  workspace text := (SELECT q.client_id FROM public.portal_requests q WHERE q.id=project);
  saved public.portal_work_events;
BEGIN
  IF current_setting('transaction_isolation')<>'read committed' OR event_kind NOT IN ('held','resumed','finished','note')
    OR (event_kind='note' AND event_note IS NULL) THEN RETURN 'conflict'; END IF;
  IF workspace IS NULL THEN RETURN 'missing'; END IF;
  PERFORM 1 FROM public.portal_memberships m
    WHERE (m.incarnation,m.issuer,m.subject,m.role)=(actor_incarnation,actor_issuer,actor_subject,'operator') AND NOT m.revoked FOR SHARE;
  IF NOT FOUND THEN RETURN 'denied'; END IF;
  PERFORM public.portal_lock_work_slot(project,workspace,NULL,fix);
  IF fix IS NOT NULL AND NOT EXISTS (SELECT 1 FROM public.portal_maintenance_authorizations d
    WHERE (d.request_id,d.client_id,d.authorization_id)=(project,workspace,fix)) THEN RETURN 'missing'; END IF;
  SELECT e.* INTO saved FROM public.portal_work_events e WHERE (e.request_id,e.submission_key)=(project,event_key);
  IF FOUND THEN
    RETURN CASE WHEN (saved.authorization_id,saved.kind,saved.reason,saved.note,saved.operator_issuer,saved.operator_subject)
      IS NOT DISTINCT FROM (fix,event_kind,event_reason,event_note,actor_issuer,actor_subject) THEN 'recorded' ELSE 'conflict' END;
  END IF;
  IF public.portal_work_latest_event(project,workspace,fix) IS DISTINCT FROM seen THEN RETURN 'conflict'; END IF;
  BEGIN
    INSERT INTO public.portal_work_events(request_id,client_id,authorization_id,submission_key,kind,reason,note,operator_issuer,operator_subject)
      VALUES(project,workspace,fix,event_key,event_kind,event_reason,event_note,actor_issuer,actor_subject);
  EXCEPTION WHEN check_violation OR not_null_violation THEN RETURN 'conflict';
  END;
  RETURN 'recorded';
END;
$$;
REVOKE ALL ON FUNCTION public.portal_record_work_event(text,text,text,text,uuid,bigint,text,text,text,text) FROM PUBLIC;

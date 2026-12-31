-- One history for a project. Settings carry the membership incarnation.
-- Every suggestion is an ordinary Pace request. Only the server links it here.
CREATE TABLE public.portal_suggestion_events (
    seq bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    project text NOT NULL,
    client_id text NOT NULL,
    feature text,
    state text NOT NULL CHECK (state IN ('enable','disable','build','ready','accepted','changed','refused','withdrawn','live')),
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    member uuid,
    preview jsonb,
    idea text,
    reason text NOT NULL DEFAULT '' CHECK (char_length(reason)<=1000),
    url text NOT NULL DEFAULT '',
    -- Only the owning requests remove history. A receipt cannot delete a
    -- different project's rows, even if an old backup links them wrongly.
    work_event bigint REFERENCES public.portal_work_events(seq) DEFERRABLE INITIALLY DEFERRED,
    FOREIGN KEY (project,client_id) REFERENCES public.portal_requests(id,client_id) ON DELETE CASCADE,
    FOREIGN KEY (feature,client_id) REFERENCES public.portal_requests(id,client_id) ON DELETE CASCADE,
    CHECK ((feature IS NULL)=(state IN ('enable','disable'))),
    CHECK (state<>'ready' OR (preview IS NOT NULL AND work_event IS NOT NULL AND idea IS NOT NULL))
);
CREATE INDEX portal_suggestion_project ON public.portal_suggestion_events(project,seq DESC);
CREATE INDEX portal_suggestion_feature ON public.portal_suggestion_events(feature,seq DESC);
CREATE UNIQUE INDEX portal_one_suggestion_build ON public.portal_suggestion_events(feature) WHERE state='build';
CREATE UNIQUE INDEX portal_one_suggestion_notice ON public.portal_suggestion_events(work_event) WHERE work_event IS NOT NULL;
REVOKE ALL ON public.portal_suggestion_events FROM PUBLIC;
CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed
    AFTER INSERT OR UPDATE OR DELETE ON public.portal_suggestion_events DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION public.portal_record_work_queue_revision();
-- The customer-first check reads both kinds of completion.
CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed
    AFTER INSERT OR UPDATE OR DELETE ON public.portal_project_handoffs DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION public.portal_record_work_queue_revision();
CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed
    AFTER INSERT OR UPDATE OR DELETE ON public.portal_delivery_checks DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION public.portal_record_work_queue_revision();
CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed
    AFTER INSERT OR UPDATE OR DELETE ON public.portal_delivery_answers DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION public.portal_record_work_queue_revision();
CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed
    AFTER INSERT OR UPDATE OR DELETE ON public.portal_project_archives DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION public.portal_record_work_queue_revision();
CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed
    AFTER INSERT OR UPDATE OR DELETE ON public.portal_workspace_archives DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION public.portal_record_work_queue_revision();

-- Closing, deleting and archiving a workspace all use the same project
-- check. A terminal suggestion can go with its parent. Fail closed if a
-- foreign key would carry any part of another project's history with it.
CREATE FUNCTION public.portal_suggestion_pending(item text)
RETURNS boolean LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
 WITH RECURSIVE tree(id) AS (
   SELECT item UNION
   SELECT r.id FROM tree JOIN public.portal_orders o ON o.request_id=tree.id
   JOIN public.portal_requests r ON r.project_order_id=o.id
 )
 SELECT EXISTS (
   SELECT 1 FROM public.portal_suggestion_events e
   LEFT JOIN public.portal_work_events w ON w.seq=e.work_event
   WHERE (e.project=item AND (
     (e.state IN ('build','ready','accepted') AND NOT EXISTS (
       SELECT 1 FROM public.portal_suggestion_events n WHERE n.feature=e.feature AND n.seq>e.seq)
       -- Nobody can finish it after hosting ends or the customer turns
       -- suggestions off. A finished preview still waits for its answer.
       AND NOT EXISTS (SELECT 1 FROM (WITH project_hosting SELECT * FROM hosting) h
         WHERE h.request_id=item AND h.ends_at<=clock_timestamp())
       AND (e.state='ready' OR NOT EXISTS (SELECT 1 FROM public.portal_suggestion_events s
         WHERE s.project=item AND s.state='disable' AND s.seq>e.seq AND NOT EXISTS (
           SELECT 1 FROM public.portal_suggestion_events later WHERE later.project=item AND later.state='enable' AND later.seq>s.seq))))
     OR e.feature=item OR e.feature NOT IN (SELECT id FROM tree)
     OR (e.work_event IS NOT NULL AND w.request_id IS DISTINCT FROM e.feature)))
   OR (e.project<>item AND (e.project IN (SELECT id FROM tree)
     OR e.feature IN (SELECT id FROM tree) OR w.request_id IN (SELECT id FROM tree)))
 )
$$;
REVOKE ALL ON FUNCTION public.portal_suggestion_pending(text) FROM PUBLIC;

-- The existing archive functions hold the project locks and work slot.
-- Record a stop in the same transaction. Removing an archive never restores
-- an earlier choice. Refuse late writes even when a caller saw an open page.
CREATE FUNCTION public.portal_suggestions_closed()
RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog,pg_temp AS $$
DECLARE
  item text;
  workspace text;
BEGIN
  IF TG_TABLE_NAME='portal_suggestion_events' THEN
    -- An unordered project never has entries in the deletion inventory.
    IF NOT EXISTS (SELECT 1 FROM public.portal_orders o
      WHERE (o.request_id,o.client_id)=(NEW.project,NEW.client_id))
    THEN RAISE EXCEPTION 'missing suggestion order' USING ERRCODE='55000'; END IF;
    IF NEW.state<>'disable' AND (
      EXISTS (SELECT 1 FROM public.portal_project_archives WHERE request_id=NEW.project)
      OR EXISTS (SELECT 1 FROM public.portal_workspace_archives WHERE workspace_id=NEW.client_id)
      OR EXISTS (SELECT 1 FROM public.portal_workspace_settings WHERE workspace_id=NEW.client_id AND closed_at IS NOT NULL))
    THEN RAISE EXCEPTION 'suggestion is closed' USING ERRCODE='55000'; END IF;
    RETURN NEW;
  END IF;
  IF TG_TABLE_NAME='portal_project_archives' THEN
    item := NEW.request_id;
    workspace := NEW.client_id;
  ELSE
    workspace := NEW.workspace_id;
  END IF;
  INSERT INTO public.portal_suggestion_events(project,client_id,state)
    SELECT project,workspace,'disable' FROM (
      SELECT DISTINCT ON (project) project,state FROM public.portal_suggestion_events
      WHERE client_id=workspace AND (item IS NULL OR project=item) AND state IN ('enable','disable')
      ORDER BY project,seq DESC
    ) choice WHERE state='enable';
  RETURN NEW;
END;
$$;
REVOKE ALL ON FUNCTION public.portal_suggestions_closed() FROM PUBLIC;
CREATE TRIGGER portal_suggestions_closed AFTER INSERT ON public.portal_project_archives
    FOR EACH ROW EXECUTE FUNCTION public.portal_suggestions_closed();
CREATE TRIGGER portal_suggestions_closed AFTER INSERT ON public.portal_workspace_archives
    FOR EACH ROW EXECUTE FUNCTION public.portal_suggestions_closed();
CREATE TRIGGER portal_suggestions_closed AFTER INSERT ON public.portal_suggestion_events
    FOR EACH ROW EXECUTE FUNCTION public.portal_suggestions_closed();

ALTER TABLE public.portal_work_notices DROP CONSTRAINT portal_work_notices_kind_check,
    ADD CONSTRAINT portal_work_notices_kind_check CHECK (kind IN ('delivery','question','suggestion'));

CREATE FUNCTION public.portal_suggestion_paid(item text, workspace text)
RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
SELECT EXISTS (
  SELECT 1 FROM public.portal_suggestion_funding(item,workspace,statement_timestamp()) f
  JOIN public.portal_orders sponsor ON (sponsor.id,sponsor.client_id)=(f.payment_order,workspace)
  WHERE f.period=to_char(statement_timestamp() AT TIME ZONE
     CASE WHEN sponsor.collection='card' OR sponsor.company_test_checkout THEN 'UTC' ELSE 'Europe/Copenhagen' END,'YYYY-MM')
    AND sponsor.collection<>'internal'
    AND NOT EXISTS (SELECT 1 FROM public.portal_project_archives WHERE request_id=item)
    AND NOT EXISTS (SELECT 1 FROM public.portal_workspace_archives WHERE workspace_id=workspace)
)
$$;
REVOKE ALL ON FUNCTION public.portal_suggestion_paid(text,text) FROM PUBLIC;

-- A customer's own work blocks discovery even before it has been reviewed.
-- A stale setting, a revoked membership or another unpaid month also blocks it.
CREATE FUNCTION public.portal_suggestion_enabled(item text, workspace text)
RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
SELECT EXISTS (
  SELECT 1 FROM (SELECT * FROM public.portal_suggestion_events e
    WHERE e.project=item AND e.client_id=workspace AND e.feature IS NULL ORDER BY seq DESC LIMIT 1) choice
  -- A later yes covers that one suggestion, also with new suggestions off.
  JOIN LATERAL (SELECT choice.member WHERE choice.state='enable' UNION ALL
    SELECT y.member FROM public.portal_suggestion_events y
    WHERE (y.project,y.client_id,y.state)=(item,workspace,'accepted') AND y.seq>choice.seq
      AND NOT EXISTS (SELECT 1 FROM public.portal_suggestion_events n WHERE n.feature=y.feature AND n.seq>y.seq)
  ) permission ON true
  JOIN public.portal_memberships m ON (m.incarnation,m.client_id,m.role)=(permission.member,workspace,'client') AND NOT m.revoked
  WHERE NOT public.portal_work_paused(item,workspace)
  AND public.portal_suggestion_paid(item,workspace)
  AND NOT EXISTS (
    SELECT 1 FROM public.portal_requests f WHERE f.client_id=workspace
      AND NOT EXISTS (SELECT 1 FROM public.portal_project_archives WHERE request_id=f.id)
      AND NOT EXISTS (SELECT 1 FROM public.portal_suggestion_events e WHERE e.feature=f.id)
      AND NOT EXISTS (SELECT 1 FROM public.portal_request_closures c WHERE c.request_id=f.id)
      AND NOT EXISTS (SELECT 1 FROM public.portal_project_handoffs h WHERE h.request_id=f.id)
      AND NOT EXISTS (SELECT 1 FROM public.portal_delivery_history() d WHERE d.request_id=f.id
        AND (d.class='pace' OR (d.class='maintenance' AND d.task IS NULL AND f.project_order_id IS NOT NULL))
        AND d.state='finished')
  )
)
$$;
REVOKE ALL ON FUNCTION public.portal_suggestion_enabled(text,text) FROM PUBLIC;

-- Use the confirmed 100 DKK net per hour in ADR 0032 only for suggestions.
-- Sum the same leased intervals as portal_work_time. The bound is the earlier
-- of the unused share and half the share less time spent on suggestions.
CREATE FUNCTION public.portal_suggestion_window(item text, judged timestamptz)
RETURNS timestamptz LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    current_item public.portal_suggestion_events;
    facts record;
    allowance bigint;
    used bigint;
    suggested bigint;
    remaining bigint;
    starts timestamptz;
BEGIN
    SELECT * INTO current_item FROM public.portal_suggestion_events e WHERE e.feature=item ORDER BY seq DESC LIMIT 1;
    IF NOT FOUND THEN RETURN 'infinity'; END IF;
    IF current_item.state NOT IN ('build','accepted')
      OR NOT public.portal_suggestion_enabled(current_item.project,current_item.client_id) THEN RETURN NULL; END IF;
    SELECT * INTO facts FROM public.portal_pace_work_facts(item,judged);
    IF NOT FOUND OR facts.price_minor<=0 OR (NOT facts.net AND facts.price_minor%5<>0) THEN RETURN NULL; END IF;
    allowance := (CASE WHEN facts.net THEN facts.price_minor ELSE facts.price_minor*4/5 END)*36/100*1000000;
    starts := date_trunc('month',judged AT TIME ZONE 'Europe/Copenhagen') AT TIME ZONE 'Europe/Copenhagen';
    SELECT coalesce(sum(t.elapsed),0),coalesce(sum(t.elapsed) FILTER (WHERE t.suggestion),0)
    INTO used,suggested FROM (
      SELECT (extract(epoch FROM least(coalesce(l.released_at,l.expires_at),judged)-greatest(l.acquired_at,starts))*1000000)::bigint elapsed,
        EXISTS (SELECT 1 FROM public.portal_suggestion_events x WHERE x.feature=l.request_id) suggestion
      FROM public.portal_work_leases l WHERE l.class='pace' AND l.client_id=current_item.client_id
        AND l.acquired_at<judged AND coalesce(l.released_at,l.expires_at)>starts
    ) t;
    remaining := least(allowance-used,allowance/2-suggested);
    IF remaining<=0 THEN RETURN NULL; END IF;
    RETURN judged+remaining*interval '1 microsecond';
END;
$$;
REVOKE ALL ON FUNCTION public.portal_suggestion_window(text,timestamptz) FROM PUBLIC;

-- Resolve only a fresh pause on the exact held window. An old release or a
-- replay with a different preview can never stand in for the current one.
CREATE FUNCTION public.portal_suggestion_pause(worker text, held bigint, attempt text)
RETURNS bigint LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
SELECT e.seq FROM public.portal_work_events e JOIN public.portal_work_leases l ON l.fence=e.fence
WHERE (l.actor_key,l.fence,e.submission_key,e.kind)=(worker,held,attempt,'paused') AND NOT e.failed
  AND e.release_transaction=pg_current_xact_id() AND e.seq=public.portal_work_latest_event(e.request_id,e.client_id,NULL)
$$;
REVOKE ALL ON FUNCTION public.portal_suggestion_pause(text,bigint,text) FROM PUBLIC;

-- Discard mail that was already due when this project last resumed, even
-- if no mail worker ran during the pause. A later reminder keeps its own date.
-- The web role sees only the answer for a real preview, not the pause log.
CREATE FUNCTION public.portal_suggestion_notice_current(preview_event bigint, reminder boolean)
RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
 SELECT count(*)=3 AND bool_and(NOT s.paused AND
   (s.seq=0 OR p.recorded_at<e.recorded_at+CASE WHEN reminder THEN interval '336 hours' ELSE interval '0' END))
 FROM public.portal_suggestion_events e
 CROSS JOIN LATERAL public.portal_work_pause_scopes(e.project,e.client_id) s
 LEFT JOIN public.portal_work_pauses p ON p.seq=s.seq
 WHERE e.state='ready' AND e.work_event=preview_event
   AND NOT EXISTS (SELECT 1 FROM public.portal_project_archives WHERE request_id=e.project)
   AND NOT EXISTS (SELECT 1 FROM public.portal_workspace_archives WHERE workspace_id=e.client_id)
$$;
REVOKE ALL ON FUNCTION public.portal_suggestion_notice_current(bigint,boolean) FROM PUBLIC;

-- A preview pauses with an observed revision. Use the same lease and
-- revision checks as a reviewed question and commit the pause. A worker
-- can still relinquish an ordinary window after its authority ends.
CREATE OR REPLACE FUNCTION public.portal_release_work_checked(
  worker text, held_fence bigint, release_key text, seen bigint, outcome text,
  release_note text, pull_request text, observed_revision bigint
) RETURNS text LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
  SELECT public.portal_release_work_checked(worker,held_fence,release_key,seen,outcome,
    release_note,pull_request,observed_revision,
    CASE WHEN outcome='paused' AND observed_revision IS NOT NULL THEN false END)
$$;

-- The client-work queue (#661): one slot serves a paid project, an included fix
-- or a pace feature. This migration installs the storage and its rules. It grants
-- no runtime access, and no pace lease is possible yet.

-- Earlier leases are all for projects. Each one is its own turn.
ALTER TABLE public.portal_work_leases
  ALTER COLUMN approval_id DROP NOT NULL,
  ALTER COLUMN approval_generation DROP NOT NULL,
  ADD COLUMN class text NOT NULL DEFAULT 'project',
  ADD COLUMN turn bigint,
  ADD COLUMN authorization_id public.portal_consent_key,
  ADD COLUMN order_id text,
  ADD COLUMN addon_id text,
  ADD COLUMN charge_period text;
UPDATE public.portal_work_leases SET turn=fence;

-- No foreign key may lead to the paying order, add-on or charge: a claim holds
-- the queue revision when the key is checked, and a refund that already holds
-- the charge waits for that revision, so the two would deadlock.
ALTER TABLE public.portal_work_leases
  ALTER COLUMN class DROP DEFAULT,
  ALTER COLUMN turn SET NOT NULL,
  ADD CONSTRAINT portal_work_lease_turn CHECK (turn BETWEEN 1 AND fence),
  ADD CONSTRAINT portal_work_lease_class CHECK (
    class IN ('project','maintenance','pace')
    AND (class='project')=(approval_id IS NOT NULL)
    AND (class='project')=(approval_generation IS NOT NULL)
    AND (class='maintenance')=(authorization_id IS NOT NULL)
    AND num_nonnulls(order_id,addon_id,charge_period)=CASE WHEN class='pace' THEN 3 ELSE 0 END),
  ADD CONSTRAINT portal_work_lease_request FOREIGN KEY (request_id,client_id)
    REFERENCES public.portal_requests(id,client_id) ON DELETE CASCADE,
  ADD CONSTRAINT portal_work_lease_fix FOREIGN KEY (request_id,client_id,authorization_id)
    REFERENCES public.portal_maintenance_authorizations(request_id,client_id,authorization_id) ON DELETE CASCADE;
CREATE INDEX portal_work_leases_item ON public.portal_work_leases(request_id,client_id,authorization_id);

-- The repository of a project. Its latest row applies.
CREATE TABLE public.portal_work_targets (
  seq bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  request_id text NOT NULL,
  client_id text NOT NULL,
  repository text NOT NULL CHECK (repository ~ '^devantler-tech/[a-z0-9][a-z0-9._-]{0,99}$'),
  operator_issuer text NOT NULL,
  operator_subject text NOT NULL,
  recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  FOREIGN KEY (request_id,client_id) REFERENCES public.portal_requests(id,client_id) ON DELETE CASCADE
);
CREATE INDEX portal_work_targets_project ON public.portal_work_targets(request_id,client_id);

-- What happened to one item. An event without a task is about the project itself.
-- The worker's events carry its fence and the operator's carry the operator, and
-- only the operator resumes or finishes. The latest event decides, and a number is
-- given before its event commits, so every writer holds the lease slot: a hold could
-- otherwise commit behind a later-numbered event that was recorded without seeing it.
CREATE TABLE public.portal_work_events (
  seq bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  request_id text NOT NULL,
  client_id text NOT NULL,
  authorization_id public.portal_consent_key,
  fence bigint CHECK (fence > 0),
  submission_key public.portal_consent_key NOT NULL,
  kind text NOT NULL CHECK (kind IN ('note','paused','ready','held','resumed','finished')),
  reason text CHECK (reason IN ('customer','operator','legal','technology','hosting-price')),
  note text CHECK (note ~ '[^[:space:]]' AND char_length(note)<=1000),
  reference text CHECK (reference ~ '^https://github\.com/devantler-tech/[a-z0-9][a-z0-9._-]{0,99}/pull/[1-9][0-9]{0,9}$'),
  operator_issuer text,
  operator_subject text,
  recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  UNIQUE (request_id,submission_key),
  CONSTRAINT portal_work_event_actor CHECK (
    (fence IS NULL)=(operator_issuer IS NOT NULL) AND (fence IS NULL)=(operator_subject IS NOT NULL)),
  CONSTRAINT portal_work_event_operator CHECK (kind NOT IN ('resumed','finished') OR fence IS NULL),
  CONSTRAINT portal_work_event_reason CHECK ((kind='held')=(reason IS NOT NULL)),
  FOREIGN KEY (request_id,client_id) REFERENCES public.portal_requests(id,client_id) ON DELETE CASCADE,
  FOREIGN KEY (request_id,client_id,authorization_id)
    REFERENCES public.portal_maintenance_authorizations(request_id,client_id,authorization_id) ON DELETE CASCADE
);
REVOKE ALL ON public.portal_work_targets,public.portal_work_events FROM PUBLIC;

-- Whether an item may be worked on at all. A fix outlives the delivery of its
-- project, so only its own events and its workspace close it.
CREATE FUNCTION public.portal_work_item_open(class text, project text, workspace text, task text) RETURNS boolean
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
SELECT coalesce((
    SELECT e.kind FROM public.portal_work_events e
    WHERE (e.request_id,e.client_id)=(project,workspace) AND e.authorization_id IS NOT DISTINCT FROM task
      AND e.kind IN ('ready','held','resumed','finished')
    ORDER BY e.seq DESC LIMIT 1
  ),'resumed')='resumed'
  AND NOT EXISTS (
    SELECT 1 FROM public.portal_workspace_settings w WHERE w.workspace_id=workspace AND w.closed_at IS NOT NULL
  )
  AND (class='maintenance' OR NOT EXISTS (
    SELECT 1 FROM public.portal_request_closures c WHERE (c.request_id,c.client_id)=(project,workspace)
    UNION ALL
    SELECT 1 FROM public.portal_order_completions d JOIN public.portal_orders o ON o.id=d.order_id
    WHERE (o.request_id,o.client_id)=(project,workspace)
  ))
$$;
REVOKE ALL ON FUNCTION public.portal_work_item_open(text,text,text,text) FROM PUBLIC;

CREATE OR REPLACE FUNCTION public.portal_assign_work_lease_fence() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog,pg_temp AS $$
BEGIN
  -- A renewal names its turn. Any other lease starts its own.
  UPDATE public.portal_work_lease_slot SET issued_fence=issued_fence+1 WHERE singleton
    RETURNING issued_fence,coalesce(NEW.turn,issued_fence) INTO NEW.fence,NEW.turn;
  IF NOT FOUND THEN
    RAISE EXCEPTION 'software lease slot is unavailable' USING ERRCODE='55000';
  END IF;
  NEW.acquired_at := clock_timestamp();
  RETURN NEW;
END;
$$;

CREATE OR REPLACE FUNCTION public.portal_validate_work_lease_selection() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog,pg_temp AS $$
BEGIN
  -- Keep the observed revision stable through commit. Source writers update
  -- it at commit, after acquiring their ordinary evidence locks. The statements
  -- below read what was committed under that revision.
  IF NOT public.portal_lock_work_queue_revision(NEW.queue_revision) THEN
    RAISE EXCEPTION 'software lease selection is no longer current' USING ERRCODE='55000';
  END IF;

  NEW.acquired_at := clock_timestamp();
  IF public.portal_work_item_open(NEW.class,NEW.request_id,NEW.client_id,NEW.authorization_id) IS NOT TRUE THEN
    RAISE EXCEPTION 'software lease item is not open' USING ERRCODE='55000';
  END IF;
  -- A class without its own authority here, such as pace, is refused.
  IF NOT EXISTS (
    SELECT 1 FROM public.portal_work_current c
    JOIN public.portal_work_approvals a
      ON (a.id,a.request_id,a.client_id)=(c.approval_id,c.request_id,c.client_id)
    WHERE NEW.class='project'
    AND (c.request_id,c.client_id,c.approval_id,c.generation)=
      (NEW.request_id,NEW.client_id,NEW.approval_id,NEW.approval_generation)
    AND NEW.acquired_at < a.expires_at
    AND NOT EXISTS (SELECT 1 FROM public.portal_work_revocations r WHERE r.approval_id=a.id)
    UNION ALL
    SELECT 1 FROM public.portal_maintenance_authorizations d
    WHERE NEW.class='maintenance'
    AND (d.request_id,d.client_id,d.authorization_id)=(NEW.request_id,NEW.client_id,NEW.authorization_id)
    AND NOT EXISTS (SELECT 1 FROM public.portal_maintenance_revocations v
      WHERE (v.request_id,v.client_id,v.authorization_id)=(d.request_id,d.client_id,d.authorization_id))
    AND public.portal_maintenance_authority(d.request_id,d.client_id,d.period_id,d.revision,d.operator_incarnation,NEW.acquired_at)='valid'
  ) THEN
    RAISE EXCEPTION 'software lease authority is no longer current' USING ERRCODE='55000';
  END IF;
  RETURN NEW;
END;
$$;

CREATE OR REPLACE FUNCTION public.portal_validate_work_lease_window() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog,pg_temp AS $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM public.portal_work_approvals a
    WHERE NEW.class='project'
      AND (a.id,a.request_id,a.client_id)=(NEW.approval_id,NEW.request_id,NEW.client_id)
      AND NEW.expires_at <= a.expires_at
    UNION ALL
    SELECT 1 FROM public.portal_maintenance_authorizations d
    JOIN public.portal_hosting_period_revisions r USING (request_id,client_id,period_id,revision)
    WHERE NEW.class='maintenance'
      AND (d.request_id,d.client_id,d.authorization_id)=(NEW.request_id,NEW.client_id,NEW.authorization_id)
      AND NEW.expires_at <= r.ends_at
  ) THEN
    RAISE EXCEPTION 'software lease ends after its authority' USING ERRCODE='55000';
  END IF;
  RETURN NEW;
END;
$$;

CREATE OR REPLACE FUNCTION public.portal_guard_work_lease_release() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog,pg_temp AS $$
DECLARE
  unreleased public.portal_work_leases := NEW;
BEGIN
  unreleased.released_at := OLD.released_at;
  IF unreleased IS DISTINCT FROM OLD THEN
    RAISE EXCEPTION 'software lease claim is immutable' USING ERRCODE='55000';
  END IF;

  IF NEW.released_at IS NOT DISTINCT FROM OLD.released_at THEN
    RETURN NEW;
  END IF;
  IF OLD.released_at IS NOT NULL THEN
    RAISE EXCEPTION 'software lease release is immutable' USING ERRCODE='55000';
  END IF;

  -- Every call locks the slot before a lease. A claim holds the slot and the
  -- queue revision while it waits for a released window, and a release with an
  -- event waits for that revision, so a release that skipped the slot would
  -- deadlock. Refuse it instead of waiting here with the lease already locked.
  PERFORM 1 FROM public.portal_work_lease_slot WHERE singleton FOR UPDATE NOWAIT;

  -- Only PostgreSQL can stamp the one transition out of an active window.
  NEW.released_at := clock_timestamp();
  IF NEW.released_at < OLD.acquired_at OR NEW.released_at >= OLD.expires_at THEN
    RAISE EXCEPTION 'software lease is no longer active' USING ERRCODE='55000';
  END IF;
  RETURN NEW;
END;
$$;

-- The remaining sources that can change which work is eligible.
DO $$
DECLARE
  source_table text;
BEGIN
  FOREACH source_table IN ARRAY ARRAY[
    'portal_order_ends', 'portal_workspace_settings', 'portal_hosting_period_revisions', 'portal_hosting_period_heads',
    'portal_maintenance_authorizations', 'portal_maintenance_revocations', 'portal_work_targets', 'portal_work_events'
  ] LOOP
    EXECUTE format('CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed
      AFTER INSERT OR UPDATE OR DELETE ON public.%I DEFERRABLE INITIALLY DEFERRED
      FOR EACH ROW EXECUTE FUNCTION public.portal_record_work_queue_revision()', source_table);
  END LOOP;
END;
$$;

-- ADR 0024: an operator's decision that one described task is included in the
-- hosting period's exact current revision. Nothing here starts work, and this
-- migration installs the storage and functions without granting runtime access.
CREATE TABLE public.portal_maintenance_authorizations (
  request_id text NOT NULL,
  client_id text NOT NULL,
  authorization_id public.portal_consent_key NOT NULL,
  period_id public.portal_consent_key NOT NULL,
  revision integer NOT NULL,
  kind text NOT NULL CHECK (kind IN ('optimization','accessibility','bug-fix','upkeep')),
  task text NOT NULL CHECK (task ~ '[^[:space:]]' AND char_length(task)<=1200),
  operator_incarnation uuid NOT NULL REFERENCES public.portal_membership_transitions(incarnation),
  recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY (request_id,client_id,authorization_id),
  FOREIGN KEY (request_id,client_id,period_id,revision)
    REFERENCES public.portal_hosting_period_revisions(request_id,client_id,period_id,revision)
);
CREATE INDEX portal_maintenance_authorization_period
  ON public.portal_maintenance_authorizations(request_id,client_id,period_id,revision);

CREATE TABLE public.portal_maintenance_revocations (
  request_id text NOT NULL,
  client_id text NOT NULL,
  authorization_id public.portal_consent_key NOT NULL,
  operator_incarnation uuid NOT NULL REFERENCES public.portal_membership_transitions(incarnation),
  recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY (request_id,client_id,authorization_id),
  FOREIGN KEY (request_id,client_id,authorization_id)
    REFERENCES public.portal_maintenance_authorizations(request_id,client_id,authorization_id)
);
REVOKE ALL ON public.portal_maintenance_authorizations,public.portal_maintenance_revocations FROM PUBLIC;

CREATE TRIGGER portal_maintenance_authorization_operator BEFORE INSERT ON public.portal_maintenance_authorizations
  FOR EACH ROW EXECUTE FUNCTION public.portal_guard_hosting_period_operator();
CREATE TRIGGER portal_maintenance_revocation_operator BEFORE INSERT ON public.portal_maintenance_revocations
  FOR EACH ROW EXECUTE FUNCTION public.portal_guard_hosting_period_operator();

-- The one policy for a task bound to a period revision and its operator. The
-- acceptor comes from the revision's own acceptance and is never supplied.
-- Facts that end authority for good read as absent, so restoring earlier
-- values cannot revive it. Closure alone pauses it; the closing action also ends
-- the acceptor's membership, which ends authority for good.
CREATE FUNCTION public.portal_maintenance_authority(
  project text, workspace text, period text, bound_revision integer, approver uuid, judged_at timestamptz
) RETURNS text
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
SELECT CASE
  WHEN NOT EXISTS (
    SELECT 1 FROM public.portal_hosting_period_heads h
    JOIN public.portal_hosting_period_revisions r USING(request_id,client_id,period_id,revision)
    JOIN public.portal_proposal_acceptances a ON a.id=r.acceptance_id
      AND (a.request_id,a.client_id,a.proposal_version,a.content_hash)=(r.request_id,r.client_id,r.proposal_version,r.content_hash)
    JOIN public.portal_memberships acceptor ON acceptor.incarnation=a.client_incarnation
      AND acceptor.client_id=r.client_id AND acceptor.role='client' AND NOT acceptor.revoked
    JOIN public.portal_memberships operator ON operator.incarnation=approver
      AND operator.role='operator' AND NOT operator.revoked
    WHERE (h.request_id,h.client_id,h.period_id,h.revision)=(project,workspace,period,bound_revision)
      AND r.state='agreed' AND judged_at<r.ends_at
  ) THEN 'absent'
  WHEN EXISTS (
    SELECT 1 FROM (
      SELECT r.starts_at,lag(r.ends_at) OVER (ORDER BY r.starts_at,r.period_id) AS previous_end
      FROM public.portal_hosting_period_heads h
      JOIN public.portal_hosting_period_revisions r USING(request_id,client_id,period_id,revision)
      WHERE (h.request_id,h.client_id)=(project,workspace)
    ) heads WHERE heads.starts_at<heads.previous_end
  ) THEN 'unavailable'
  WHEN EXISTS (
    SELECT 1 FROM public.portal_workspace_settings w WHERE w.workspace_id=workspace AND w.closed_at IS NOT NULL
  ) OR NOT EXISTS (
    SELECT 1 FROM public.portal_hosting_period_revisions r
    WHERE (r.request_id,r.client_id,r.period_id,r.revision)=(project,workspace,period,bound_revision)
      AND r.starts_at<=judged_at
  ) THEN 'paused'
  ELSE 'valid'
END
$$;
REVOKE ALL ON FUNCTION public.portal_maintenance_authority(text,text,text,integer,uuid,timestamptz) FROM PUBLIC;

-- Tasks that still carry authority come first, so a long history can never hide
-- one that may need revoking. Revocation outlives closure, and so does the list.
CREATE FUNCTION public.portal_operator_maintenance_authorizations(
  project text, workspace text, actor_issuer text, actor_subject text, actor_incarnation uuid, listed integer
) RETURNS TABLE(authorization_id text, kind text, task text, period_id text, revision integer, state text, recorded_at timestamptz, revoked_at timestamptz)
LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
WITH judged AS MATERIALIZED (SELECT clock_timestamp() AS at),
tasks AS MATERIALIZED (
  SELECT d.*,v.recorded_at AS revoked_at,CASE WHEN v.authorization_id IS NOT NULL THEN 'absent'
    ELSE public.portal_maintenance_authority(d.request_id,d.client_id,d.period_id,d.revision,d.operator_incarnation,judged.at) END AS state
  FROM judged CROSS JOIN public.portal_maintenance_authorizations d
  LEFT JOIN public.portal_maintenance_revocations v USING(request_id,client_id,authorization_id)
  WHERE (d.request_id,d.client_id)=(project,workspace)
    AND EXISTS (SELECT 1 FROM public.portal_memberships m WHERE m.incarnation=actor_incarnation
      AND (m.issuer,m.subject,m.role)=(actor_issuer,actor_subject,'operator') AND NOT m.revoked)
)
SELECT t.authorization_id::text,t.kind,t.task,t.period_id::text,t.revision,t.state,t.recorded_at,t.revoked_at
FROM tasks t ORDER BY (t.state='absent'),t.recorded_at DESC,t.authorization_id
LIMIT greatest(0,least(listed,101))
$$;
REVOKE ALL ON FUNCTION public.portal_operator_maintenance_authorizations(text,text,text,text,uuid,integer) FROM PUBLIC;

-- Every hosting writer takes the workspace, then memberships in identity order,
-- then the entitlement. Each later statement reads a fresh snapshot after the
-- preceding wait, including the revision's acceptor, so callers judge authority
-- only after this returns 'locked'.
CREATE FUNCTION public.portal_lock_maintenance_decision(
  project text, workspace text, actor_issuer text, actor_subject text, actor_incarnation uuid, period text, bound_revision integer
) RETURNS text
LANGUAGE plpgsql VOLATILE SET search_path=pg_catalog,pg_temp AS $$
BEGIN
  IF current_setting('transaction_isolation')<>'read committed' THEN RETURN 'conflict'; END IF;
  IF workspace IS NULL THEN RETURN 'missing'; END IF;
  PERFORM pg_advisory_xact_lock(1869820525,hashtext(workspace));
  PERFORM 1 FROM public.portal_memberships m WHERE m.incarnation=actor_incarnation
    OR m.incarnation=(SELECT a.client_incarnation FROM public.portal_hosting_period_revisions r
      JOIN public.portal_proposal_acceptances a ON a.id=r.acceptance_id
      WHERE (r.request_id,r.client_id,r.period_id,r.revision)=(project,workspace,period,bound_revision))
    ORDER BY m.issuer COLLATE "C",m.subject COLLATE "C",m.client_id COLLATE "C" FOR SHARE OF m;
  PERFORM 1 FROM public.portal_memberships m WHERE m.incarnation=actor_incarnation
    AND (m.issuer,m.subject,m.role)=(actor_issuer,actor_subject,'operator') AND NOT m.revoked;
  IF NOT FOUND THEN RETURN 'denied'; END IF;
  PERFORM 1 FROM public.portal_hosting_entitlements e WHERE (e.request_id,e.client_id)=(project,workspace) FOR UPDATE;
  RETURN CASE WHEN FOUND THEN 'locked' ELSE 'conflict' END;
END;
$$;
REVOKE ALL ON FUNCTION public.portal_lock_maintenance_decision(text,text,text,text,uuid,text,integer) FROM PUBLIC;

CREATE FUNCTION public.portal_authorize_maintenance(
  project text, actor_issuer text, actor_subject text, actor_incarnation uuid,
  decision text, period text, bound_revision integer, task_kind text, task_text text
) RETURNS text
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
  workspace text := (SELECT q.client_id FROM public.portal_requests q WHERE q.id=project);
  outcome text;
  saved record;
BEGIN
  IF NOT coalesce(decision ~ '^[A-Z2-7]{26}$',false) OR task_kind IS NULL OR task_kind NOT IN ('optimization','accessibility','bug-fix','upkeep')
    OR NOT coalesce(task_text ~ '[^[:space:]]' AND char_length(task_text)<=1200,false) THEN
    RETURN 'conflict';
  END IF;
  outcome := public.portal_lock_maintenance_decision(project,workspace,actor_issuer,actor_subject,actor_incarnation,period,bound_revision);
  IF outcome<>'locked' THEN RETURN outcome; END IF;
  SELECT d.*,EXISTS (SELECT 1 FROM public.portal_maintenance_revocations v
      WHERE (v.request_id,v.client_id,v.authorization_id)=(d.request_id,d.client_id,d.authorization_id)) AS withdrawn
    INTO saved FROM public.portal_maintenance_authorizations d
    WHERE (d.request_id,d.client_id,d.authorization_id)=(project,workspace,decision);
  IF FOUND THEN
    -- An exact repeat by the same operator changes nothing and revives nothing.
    RETURN CASE WHEN NOT saved.withdrawn AND (saved.period_id::text,saved.revision,saved.kind,saved.task,saved.operator_incarnation)
      =(period,bound_revision,task_kind,task_text,actor_incarnation)
      AND public.portal_maintenance_authority(project,workspace,period,bound_revision,actor_incarnation,clock_timestamp())='valid' THEN 'recorded' ELSE 'conflict' END;
  END IF;
  -- Coverage is judged inside the insert, at fresh database time.
  -- The bound admits new decisions only. Recorded tasks and revocation never read it.
  IF (SELECT count(*) FROM public.portal_maintenance_authorizations d
    WHERE (d.request_id,d.client_id,d.period_id,d.revision)=(project,workspace,period,bound_revision))>=100 THEN
    RETURN 'conflict';
  END IF;
  INSERT INTO public.portal_maintenance_authorizations(request_id,client_id,authorization_id,period_id,revision,kind,task,operator_incarnation)
    SELECT project,workspace,decision,period,bound_revision,task_kind,task_text,actor_incarnation
    WHERE public.portal_maintenance_authority(project,workspace,period,bound_revision,actor_incarnation,clock_timestamp())='valid';
  RETURN CASE WHEN FOUND THEN 'recorded' ELSE 'conflict' END;
END;
$$;
REVOKE ALL ON FUNCTION public.portal_authorize_maintenance(text,text,text,uuid,text,text,integer,text,text) FROM PUBLIC;

-- Revocation needs only current operator access: no active period, no open
-- workspace and no remaining membership of the original approver or acceptor.
CREATE FUNCTION public.portal_revoke_maintenance(
  project text, actor_issuer text, actor_subject text, actor_incarnation uuid, decision text
) RETURNS text
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
  workspace text := (SELECT q.client_id FROM public.portal_requests q WHERE q.id=project);
  outcome text := public.portal_lock_maintenance_decision(project,workspace,actor_issuer,actor_subject,actor_incarnation,NULL,NULL);
  withdrawn_by uuid;
BEGIN
  IF outcome<>'locked' THEN RETURN outcome; END IF;
  PERFORM 1 FROM public.portal_maintenance_authorizations d
    WHERE (d.request_id,d.client_id,d.authorization_id)=(project,workspace,decision);
  IF NOT FOUND THEN RETURN 'conflict'; END IF;
  SELECT v.operator_incarnation INTO withdrawn_by FROM public.portal_maintenance_revocations v
    WHERE (v.request_id,v.client_id,v.authorization_id)=(project,workspace,decision);
  IF FOUND THEN RETURN CASE WHEN withdrawn_by=actor_incarnation THEN 'recorded' ELSE 'conflict' END; END IF;
  INSERT INTO public.portal_maintenance_revocations(request_id,client_id,authorization_id,operator_incarnation)
    VALUES(project,workspace,decision,actor_incarnation);
  RETURN 'recorded';
END;
$$;
REVOKE ALL ON FUNCTION public.portal_revoke_maintenance(text,text,text,uuid,text) FROM PUBLIC;

CREATE TABLE public.portal_request_revisions (
  request_id text NOT NULL,
  client_id text NOT NULL,
  revision integer NOT NULL CHECK (revision > 0),
  submission_key text NOT NULL CHECK (submission_key ~ '^[A-Z2-7]{26}$'),
  client_incarnation uuid NOT NULL,
  product text NOT NULL CHECK (product IN ('website','app','service','other')),
  title text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 120),
  brief text NOT NULL CHECK (char_length(brief) BETWEEN 1 AND 1200),
  request_hosting text NOT NULL CHECK (request_hosting IN ('','include','standalone')),
  request_pace text NOT NULL CHECK (request_pace = '' OR
    (request_hosting = 'include' AND request_pace IN ('pace-slow','pace-medium','pace-fast'))),
  request_addons text[] NOT NULL,
  recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY (request_id,client_id,revision),
  UNIQUE (request_id,client_id,submission_key),
  FOREIGN KEY (request_id,client_id) REFERENCES public.portal_requests(id,client_id) ON DELETE CASCADE
);

ALTER TABLE public.portal_proposals
  ADD COLUMN request_revision integer NOT NULL DEFAULT 0 CHECK (request_revision >= 0);

-- A rolling older web process has only revision-zero drafts. Refuse an
-- outdated share even if that process has no application-level revision check.
CREATE FUNCTION public.portal_guard_offered_request_revision() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
  IF NEW.action = 'share' THEN
    PERFORM pg_advisory_xact_lock(1869820518,hashtext(NEW.request_id));
    IF NOT EXISTS (SELECT 1 FROM public.portal_proposals p
      WHERE (p.request_id,p.client_id,p.version) = (NEW.request_id,NEW.client_id,NEW.proposal_version)
        AND p.request_revision = COALESCE((
          SELECT max(r.revision) FROM public.portal_request_revisions r
          WHERE (r.request_id,r.client_id) = (NEW.request_id,NEW.client_id)
        ),0)) THEN
      RAISE EXCEPTION 'offer belongs to an earlier request revision' USING ERRCODE = '23514';
    END IF;
  END IF;
  RETURN NEW;
END
$$;

CREATE TRIGGER portal_offered_request_revision BEFORE INSERT ON public.portal_proposal_visibility
  FOR EACH ROW EXECUTE FUNCTION public.portal_guard_offered_request_revision();

CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed
  AFTER INSERT OR UPDATE OR DELETE ON public.portal_request_revisions
  DEFERRABLE INITIALLY DEFERRED FOR EACH ROW
  EXECUTE FUNCTION public.portal_record_work_queue_revision();

-- An owned window uses the latest saved customer brief while preserving its
-- existing scope, evidence and tenant boundaries.
CREATE OR REPLACE FUNCTION public.portal_current_work(worker text)
RETURNS TABLE(fence bigint, class text, request_id text, client_id text, authorization_id text,
  expires_at timestamptz, turn_ends_at timestamptz, repository text, latest_event bigint, title text, brief text,
  kind text, task text, scope text, deliverables text, instruction text, notes text[])
LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
WITH judged AS MATERIALIZED (SELECT clock_timestamp() AS at)
SELECT l.fence,l.class,l.request_id,l.client_id,l.authorization_id::text,
  l.expires_at,public.portal_work_turn_end(l.class,l.client_id,t.acquired_at),l.repository,
  public.portal_work_latest_event(l.request_id,l.client_id,l.authorization_id),
  coalesce(latest.title,q.title),coalesce(latest.brief,q.brief),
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
LEFT JOIN LATERAL (
  SELECT revision.title,revision.brief FROM public.portal_request_revisions revision
  WHERE (revision.request_id,revision.client_id)=(q.id,q.client_id)
  ORDER BY revision.revision DESC LIMIT 1
) latest ON true
LEFT JOIN public.portal_work_approvals a ON (a.id,a.request_id,a.client_id)=(l.approval_id,l.request_id,l.client_id)
LEFT JOIN public.portal_proposals p ON (p.request_id,p.client_id,p.version)=(a.request_id,a.client_id,a.proposal_version)
LEFT JOIN public.portal_maintenance_authorizations d
  ON (d.request_id,d.client_id,d.authorization_id)=(l.request_id,l.client_id,l.authorization_id)
LEFT JOIN public.portal_hosting_period_revisions r
  ON (r.request_id,r.client_id,r.period_id,r.revision)=(d.request_id,d.client_id,d.period_id,d.revision)
WHERE l.actor_key=worker AND judged.at<coalesce(l.released_at,l.expires_at)
$$;

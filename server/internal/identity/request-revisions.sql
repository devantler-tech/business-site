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

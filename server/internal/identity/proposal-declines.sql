CREATE TABLE public.portal_proposal_declines (
  request_id text NOT NULL,
  client_id text NOT NULL,
  proposal_version integer NOT NULL,
  visibility_event portal_consent_event NOT NULL,
  content_hash portal_consent_hash NOT NULL,
  context_key portal_consent_key NOT NULL,
  client_incarnation uuid NOT NULL,
  recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY(request_id,client_id,proposal_version),
  UNIQUE(request_id,context_key),
  FOREIGN KEY(request_id,client_id) REFERENCES public.portal_requests(id,client_id),
  FOREIGN KEY(request_id,proposal_version)
    REFERENCES public.portal_proposals(request_id,version) ON DELETE CASCADE
);

-- Protect decisions recorded during a rolling deployment. Both application
-- writers already hold this request lock. The triggers also protect older
-- writers that know only about acceptance.
CREATE FUNCTION public.portal_guard_single_proposal_decision() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, pg_temp AS $$
BEGIN
  PERFORM pg_advisory_xact_lock(1869820518,hashtext(NEW.request_id));
  IF TG_TABLE_NAME = 'portal_proposal_acceptances' THEN
    IF EXISTS (SELECT 1 FROM public.portal_proposal_declines d
      WHERE (d.request_id,d.client_id,d.proposal_version) = (NEW.request_id,NEW.client_id,NEW.proposal_version)) THEN
      RAISE EXCEPTION 'offer already declined' USING ERRCODE = '23514';
    END IF;
  ELSIF EXISTS (SELECT 1 FROM public.portal_proposal_acceptances a
    WHERE (a.request_id,a.client_id,a.proposal_version) = (NEW.request_id,NEW.client_id,NEW.proposal_version)) THEN
    RAISE EXCEPTION 'offer already accepted' USING ERRCODE = '23514';
  END IF;
  RETURN NEW;
END
$$;

CREATE TRIGGER portal_single_proposal_decision BEFORE INSERT ON public.portal_proposal_declines
  FOR EACH ROW EXECUTE FUNCTION public.portal_guard_single_proposal_decision();
CREATE TRIGGER portal_single_proposal_decision BEFORE INSERT ON public.portal_proposal_acceptances
  FOR EACH ROW EXECUTE FUNCTION public.portal_guard_single_proposal_decision();

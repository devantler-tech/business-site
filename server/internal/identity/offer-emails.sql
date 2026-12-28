-- The customer gets one email when an offer, or a new version of it, is shared
-- (#1711). The email goes with the offer. An attempt is saved as unconfirmed
-- before it is made, so a lost reply never sends the email twice.
CREATE TABLE public.portal_offer_mails (
  request_id text NOT NULL,
  event integer NOT NULL,
  state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','unconfirmed','sent','declined')),
  failed_attempts smallint NOT NULL DEFAULT 0 CHECK (failed_attempts BETWEEN 0 AND 4),
  queued_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  retry_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY (request_id,event),
  FOREIGN KEY (request_id,event) REFERENCES public.portal_proposal_visibility(request_id,event) ON DELETE CASCADE
);
CREATE INDEX portal_offer_mails_queue ON public.portal_offer_mails(retry_at) WHERE state='queued';

-- The language the customer wrote the request in. Earlier requests have none.
ALTER TABLE public.portal_requests ADD COLUMN language text CHECK (language IN ('da','en'));

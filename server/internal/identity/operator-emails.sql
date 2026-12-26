-- The operator gets one email for each new request, answer to an offer, order and
-- withdrawal (#1711). The mail worker finds the events itself, so an email can never
-- block what the customer does. A row goes with its request. An attempt is saved as
-- unconfirmed before it is made, so a lost reply never sends the email twice.
CREATE TABLE public.portal_operator_mails (
  kind text NOT NULL CHECK (kind IN ('request','accepted','declined','order','withdrawal')),
  request_id text NOT NULL REFERENCES public.portal_requests(id) ON DELETE CASCADE,
  version integer NOT NULL DEFAULT 0 CHECK (version >= 0), -- the offer version of an answer
  state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','unconfirmed','sent')),
  failed_attempts smallint NOT NULL DEFAULT 0 CHECK (failed_attempts BETWEEN 0 AND 4),
  retry_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY (kind,request_id,version)
);
CREATE INDEX portal_operator_mails_request ON public.portal_operator_mails(request_id);
CREATE INDEX portal_operator_mails_queue ON public.portal_operator_mails(retry_at) WHERE state='queued';

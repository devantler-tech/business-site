-- The customer gets one email when the project waits for them, is ready for their review or
-- is delivered (#1904). event is the revision of the shared status, and 0 for the delivery.
-- An attempt is saved as unconfirmed before it is made, so a lost reply never sends the
-- email twice.
CREATE TABLE public.portal_progress_mails (
  request_id text NOT NULL REFERENCES public.portal_requests(id) ON DELETE CASCADE,
  event bigint NOT NULL CHECK (event>=0),
  queued_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  retry_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  failed_attempts smallint NOT NULL DEFAULT 0 CHECK (failed_attempts BETWEEN 0 AND 4),
  kind text NOT NULL CHECK (kind IN ('awaiting-input','ready-for-review','complete','partial')),
  state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','unconfirmed','sent','declined')),
  PRIMARY KEY (request_id,event),
  CHECK ((event=0)=(kind IN ('complete','partial')))
);
CREATE INDEX portal_progress_mails_queue ON public.portal_progress_mails(retry_at) WHERE state='queued';
REVOKE ALL ON public.portal_progress_mails FROM PUBLIC;

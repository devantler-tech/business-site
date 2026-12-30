-- v147 (#2132). The customer gets one email when the code of a stopped project is ready to
-- collect. event is the last day to collect it, in seconds, so one stop gives one email even
-- when what was paid changes later. An attempt is saved as unconfirmed before it is made.
CREATE TABLE public.portal_code_mails (
    request_id text NOT NULL REFERENCES public.portal_requests(id) ON DELETE CASCADE,
    event bigint NOT NULL CHECK (event>0),
    collect_until timestamptz NOT NULL,
    queued_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    retry_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    failed_attempts smallint NOT NULL DEFAULT 0 CHECK (failed_attempts BETWEEN 0 AND 4),
    state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','unconfirmed','sent','declined')),
    PRIMARY KEY (request_id,event)
);
CREATE INDEX portal_code_mails_queue ON public.portal_code_mails(retry_at) WHERE state='queued';
REVOKE ALL ON public.portal_code_mails FROM PUBLIC;

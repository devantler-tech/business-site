-- Delivery and its single reminder have opposite signs of the same event number.
-- Only the request and its current event can supply the address and the message.
CREATE TABLE public.portal_work_notices (
    request_id text NOT NULL REFERENCES public.portal_requests(id) ON DELETE CASCADE,
    event bigint NOT NULL CHECK (event<>0),
    kind text NOT NULL CHECK (kind IN ('delivery','question')),
    queued_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    sent_at timestamptz,
    retry_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    failed_attempts smallint NOT NULL DEFAULT 0 CHECK (failed_attempts BETWEEN 0 AND 4),
    state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','unconfirmed','sent','declined')),
    CHECK ((state='sent')=(sent_at IS NOT NULL)),
    PRIMARY KEY (request_id,event)
);
CREATE INDEX portal_work_notices_queue ON public.portal_work_notices(retry_at) WHERE state='queued';
REVOKE ALL ON public.portal_work_notices FROM PUBLIC;

-- A visitor can ask for an account with a name and an email address (#1859). A row
-- proves nothing before its owner confirms the address, and it is deleted 24 hours
-- after it was made. The mail worker makes the confirmation code when it sends the
-- email, so only the code's digest is ever stored. An attempt is saved as
-- unconfirmed before it is made, so a lost reply never sends the email twice.
CREATE TABLE public.portal_sign_up_requests (
  id text PRIMARY KEY CHECK (id ~ '^[A-Z2-7]{26}$'),
  asked_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  language text NOT NULL CHECK (language IN ('da','en')),
  first_name text NOT NULL CHECK (char_length(first_name) BETWEEN 1 AND 100),
  last_name text NOT NULL CHECK (char_length(last_name) BETWEEN 1 AND 100),
  email text NOT NULL CHECK (char_length(email) BETWEEN 3 AND 254),
  code_digest bytea UNIQUE CHECK (octet_length(code_digest)=32),
  confirmed_at timestamptz,
  state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','unconfirmed','sent')),
  failed_attempts smallint NOT NULL DEFAULT 0 CHECK (failed_attempts BETWEEN 0 AND 4),
  retry_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  CHECK (confirmed_at IS NULL OR code_digest IS NOT NULL)
);
CREATE INDEX portal_sign_up_requests_asked ON public.portal_sign_up_requests(asked_at);

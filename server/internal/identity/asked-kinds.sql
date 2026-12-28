-- The operator counts the kinds of software that people ask for and we don't build yet (#1916).
-- A row with a client_id marks that customer's request, has the request's id and goes with it.
-- A row without one counts a question from an email or the contact form. A row holds the kind
-- and the time only, never who asked or what they wrote.
CREATE TABLE public.portal_asked_kinds (
  id text PRIMARY KEY,
  client_id text,
  kind text NOT NULL CHECK (kind IN ('phone-app','desktop','shop','other')),
  counted_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  FOREIGN KEY (id,client_id) REFERENCES public.portal_requests(id,client_id) ON DELETE CASCADE
);
REVOKE ALL ON public.portal_asked_kinds FROM PUBLIC;

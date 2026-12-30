-- What a new customer answered to "Who are you?" with their first request. It is asked
-- once, never changed, and goes with the workspace. No row means it has not been answered.
CREATE TABLE public.portal_customer_introductions (
  client_id text PRIMARY KEY REFERENCES public.portal_workspaces(id) ON DELETE CASCADE,
  kind text NOT NULL CHECK (kind IN ('private','company')),
  name text NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
  company text NOT NULL CHECK (length(company)<=160 AND (company<>'')=(kind='company')),
  cvr text NOT NULL CHECK (cvr='' OR (kind='company' AND cvr ~ '^[0-9]{8}$')),
  website text NOT NULL CHECK (length(website)<=200),
  about text NOT NULL CHECK (length(about) BETWEEN 1 AND 300),
  answered_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
REVOKE ALL ON public.portal_customer_introductions FROM PUBLIC;

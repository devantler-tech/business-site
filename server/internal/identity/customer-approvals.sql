-- The operator's own yes to a new customer. It is given once per workspace and never
-- withdrawn. No row means that nobody has answered, which is never an approval.
CREATE TABLE public.portal_customer_approvals (
  client_id text PRIMARY KEY REFERENCES public.portal_workspaces(id) ON DELETE CASCADE,
  operator_issuer text NOT NULL,
  operator_subject text NOT NULL,
  approved_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
REVOKE ALL ON public.portal_customer_approvals FROM PUBLIC;

-- The operator can start a project in a customer's workspace, so the customer gets an
-- offer without sending a request first (#1884). The mark says who wrote the request.
-- A feature for a project the customer already has still comes from the customer.
ALTER TABLE public.portal_requests
  ADD COLUMN started_by_operator boolean NOT NULL DEFAULT false,
  ADD CONSTRAINT portal_requests_operator_starts_projects
    CHECK (NOT started_by_operator OR project_order_id IS NULL);

-- The operator gets one email an hour about the customers who opened a workspace
-- themselves and what they asked for before their first order (#1861). A row names
-- the workspace or the request, and goes with it. Rows are added together, and no
-- more are added for an hour after the latest attempt.
ALTER TABLE public.portal_operator_mails
  DROP CONSTRAINT portal_operator_mails_kind_check,
  ADD COLUMN workspace_id text UNIQUE REFERENCES public.portal_workspaces(id) ON DELETE CASCADE,
  ADD CONSTRAINT portal_operator_mails_kind_check CHECK (
    (kind IN ('request','accepted','declined','order','withdrawal') AND request_id IS NOT NULL AND report_id IS NULL AND workspace_id IS NULL) OR
    (kind IN ('problem','hosting') AND request_id IS NULL AND report_id IS NOT NULL AND workspace_id IS NULL AND version=0) OR
    (kind='new-customer' AND num_nonnulls(request_id,workspace_id)=1 AND report_id IS NULL AND version=0));

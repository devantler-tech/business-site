-- The operator gets one email when a customer answers that a delivery has a problem or that
-- they have a question (#1905). A row in the new table says that the operator has dealt with
-- the answer. It holds nothing from the answer and goes with it.
ALTER TABLE public.portal_operator_mails
  DROP CONSTRAINT portal_operator_mails_kind_check,
  ADD CONSTRAINT portal_operator_mails_kind_check CHECK (
    (kind IN ('request','accepted','declined','order','withdrawal','feedback') AND request_id IS NOT NULL AND report_id IS NULL AND workspace_id IS NULL) OR
    (kind IN ('problem','hosting') AND request_id IS NULL AND report_id IS NOT NULL AND workspace_id IS NULL AND version=0) OR
    (kind='new-customer' AND num_nonnulls(request_id,workspace_id)=1 AND report_id IS NULL AND version=0));

CREATE TABLE public.portal_feedback_follow_ups (
  request_id text NOT NULL,
  client_id text NOT NULL,
  operator_issuer text NOT NULL,
  operator_subject text NOT NULL,
  handled_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY (request_id,client_id),
  FOREIGN KEY (request_id,client_id) REFERENCES public.portal_project_feedback(request_id,client_id) ON DELETE CASCADE
);
REVOKE ALL ON public.portal_feedback_follow_ups FROM PUBLIC;

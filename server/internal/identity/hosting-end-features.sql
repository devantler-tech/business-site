-- An automatic closure names the feature's own hosting order. Neither the
-- customer nor the operator chose to close this request.
ALTER TABLE public.portal_requests
  ADD CONSTRAINT portal_feature_order UNIQUE (id,client_id,project_order_id);

ALTER TABLE public.portal_request_closures
  ADD COLUMN ended_project_order text,
  ADD FOREIGN KEY (request_id,client_id,ended_project_order)
    REFERENCES public.portal_requests(id,client_id,project_order_id),
  DROP CONSTRAINT portal_request_closure_actor,
  ADD CONSTRAINT portal_request_closure_actor CHECK (
    (num_nonnulls(operator_issuer,operator_subject)=2 AND num_nonnulls(client_issuer,client_subject,agreed_notice,ended_project_order)=0)
    OR (num_nonnulls(operator_issuer,operator_subject,ended_project_order)=0 AND num_nonnulls(client_issuer,client_subject,agreed_notice)=3)
    OR (ended_project_order IS NOT NULL AND num_nonnulls(operator_issuer,operator_subject,client_issuer,client_subject,agreed_notice)=0));

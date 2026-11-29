-- A customer cancels their own request before it is ordered (#897). It is a closure,
-- so the request no longer counts as work in progress and the client-work queue
-- refuses it. It names who cancelled and holds the exact text they agreed to.
ALTER TABLE public.portal_request_closures
  ALTER COLUMN operator_issuer DROP NOT NULL,
  ALTER COLUMN operator_subject DROP NOT NULL,
  ADD COLUMN client_issuer text,
  ADD COLUMN client_subject text,
  ADD COLUMN agreed_notice text CHECK (agreed_notice ~ '[^[:space:]]' AND char_length(agreed_notice)<=2000),
  ADD CONSTRAINT portal_request_closure_actor CHECK (
    (num_nonnulls(operator_issuer,operator_subject)=2 AND num_nonnulls(client_issuer,client_subject,agreed_notice)=0)
    OR (num_nonnulls(operator_issuer,operator_subject)=0 AND num_nonnulls(client_issuer,client_subject,agreed_notice)=3));

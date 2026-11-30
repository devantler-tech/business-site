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

-- A customer's own closure ends every kind of work on the request. The operator's ends
-- the project and its pace features, and a fix outlives it as before.
CREATE OR REPLACE FUNCTION public.portal_work_item_open(class text, project text, workspace text, task text) RETURNS boolean
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
SELECT coalesce((
    SELECT e.kind FROM public.portal_work_events e
    WHERE (e.request_id,e.client_id)=(project,workspace) AND e.authorization_id IS NOT DISTINCT FROM task
      AND e.kind IN ('ready','held','resumed','finished')
    ORDER BY e.seq DESC LIMIT 1
  ),'resumed')='resumed'
  AND NOT EXISTS (
    SELECT 1 FROM public.portal_workspace_settings w WHERE w.workspace_id=workspace AND w.closed_at IS NOT NULL
  )
  AND (class='maintenance' OR NOT EXISTS (
    SELECT 1 FROM public.portal_request_closures c WHERE (c.request_id,c.client_id)=(project,workspace)
    UNION ALL
    SELECT 1 FROM public.portal_order_completions d JOIN public.portal_orders o ON o.id=d.order_id
    WHERE (o.request_id,o.client_id)=(project,workspace)
  ))
  AND NOT EXISTS (
    SELECT 1 FROM public.portal_request_closures c
    WHERE (c.request_id,c.client_id)=(project,workspace) AND c.client_subject IS NOT NULL
  )
$$;

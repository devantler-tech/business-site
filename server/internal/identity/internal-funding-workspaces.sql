CREATE TABLE public.portal_internal_funding_workspaces (
    workspace_id text PRIMARY KEY CHECK (workspace_id = 'devantler-tech')
        REFERENCES public.portal_workspaces(id) ON DELETE CASCADE
);
REVOKE ALL ON public.portal_internal_funding_workspaces FROM PUBLIC;

ALTER TABLE public.portal_orders
    DROP CONSTRAINT portal_orders_collection_check,
    ADD CONSTRAINT portal_orders_collection_check CHECK (collection IN ('invoice', 'card', 'internal')),
    ADD COLUMN internal_funding_workspace text GENERATED ALWAYS AS (
        CASE WHEN collection = 'internal' THEN client_id END
    ) STORED REFERENCES public.portal_internal_funding_workspaces(workspace_id);

ALTER TABLE public.portal_orders
    ADD CONSTRAINT portal_order_internal_work_binding UNIQUE (id, internal_funding_workspace);

ALTER TABLE public.portal_work_approvals
    DROP CONSTRAINT portal_work_approval_one_binding,
    DROP CONSTRAINT portal_work_approvals_check,
    ADD COLUMN internal_funding_workspace text GENERATED ALWAYS AS (
        CASE WHEN order_id IS NOT NULL AND charge_period IS NULL THEN client_id END
    ) STORED,
    ADD CONSTRAINT portal_work_approval_internal_order
        FOREIGN KEY (order_id, internal_funding_workspace)
        REFERENCES public.portal_orders(id, internal_funding_workspace),
    ADD CONSTRAINT portal_work_approval_one_binding CHECK (
        (invoice_sequence IS NOT NULL AND order_id IS NULL AND charge_period IS NULL)
        OR (invoice_sequence IS NULL AND order_id IS NOT NULL)
    ),
    ADD CONSTRAINT portal_work_approval_funded_amount CHECK (
        amount_minor BETWEEN 0 AND 1000000000 AND net_minor + vat_minor = amount_minor
        AND (amount_minor = 0) = (internal_funding_workspace IS NOT NULL)
    );

-- The linked project and its Pace sponsor must share the same funding kind.
-- Internal orders carry the workspace grant through their generated foreign key.
CREATE OR REPLACE FUNCTION public.portal_pace_funding(feature text, workspace text, at_time timestamptz)
RETURNS TABLE (tier text, payment_order text, period text)
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
  WITH order_periods AS (
    SELECT o.id, o.internal_funding_workspace, o.monthly_minor, o.monthly_from,
           date_trunc('month', at_time AT TIME ZONE
             CASE WHEN o.collection='card' THEN 'UTC' ELSE 'Europe/Copenhagen' END)::date AS month
    FROM public.portal_orders o
    WHERE o.client_id=workspace AND o.monthly_minor>0 AND o.placed_at<=at_time
      AND NOT EXISTS (SELECT 1 FROM public.portal_order_withdrawals w WHERE w.order_id=o.id)
      AND NOT EXISTS (SELECT 1 FROM public.portal_card_cancellations x WHERE x.order_id=o.id AND x.cancel_at<=at_time)
  ), active_orders AS (
    SELECT o.* FROM order_periods o
    WHERE o.monthly_from<=o.month AND NOT EXISTS (
      SELECT 1 FROM public.portal_order_ends e WHERE e.order_id=o.id AND e.last_month<o.month
    )
  ), linked_project AS (
    SELECT project.internal_funding_workspace
    FROM active_orders project
    JOIN public.portal_requests f ON (f.project_order_id,f.client_id)=(project.id,workspace)
    LEFT JOIN public.portal_workspace_settings s ON s.workspace_id=f.client_id
    LEFT JOIN public.portal_request_closures c ON (c.request_id,c.client_id)=(f.id,f.client_id)
    WHERE f.id=feature AND f.submitted_at<=at_time AND s.closed_at IS NULL AND c.request_id IS NULL
  )
  SELECT substr(a.addon_id,6), sponsor.id, coalesce(paid.period,to_char(sponsor.month,'YYYY-MM'))
  FROM linked_project project
  JOIN active_orders sponsor ON sponsor.internal_funding_workspace IS NOT DISTINCT FROM project.internal_funding_workspace
  JOIN public.portal_order_addons a ON a.order_id=sponsor.id
  LEFT JOIN LATERAL (
    SELECT charge.period, charge.settled_at
    FROM public.portal_order_charges charge
    WHERE sponsor.internal_funding_workspace IS NULL AND charge.order_id=sponsor.id
      AND charge.state='settled' AND charge.settled_at<=at_time AND nullif(btrim(charge.provider_ref),'') IS NOT NULL
      AND charge.period>=to_char(sponsor.monthly_from,'YYYY-MM')
      AND (charge.period=to_char(sponsor.month,'YYYY-MM') OR
           (extract(day FROM at_time AT TIME ZONE 'Europe/Copenhagen') <= 14
            AND charge.period=to_char(sponsor.month-interval '1 month','YYYY-MM')))
      AND NOT EXISTS (SELECT 1 FROM public.portal_charge_reversals r WHERE r.order_id=sponsor.id
        AND r.period IN (charge.period,to_char(sponsor.month,'YYYY-MM')))
      AND charge.gross_minor=sponsor.monthly_minor-coalesce((
        SELECT sum(ended.unit_minor*ended.quantity)
        FROM public.portal_order_addons ended
        JOIN public.portal_addon_ends e ON (e.order_id,e.addon_id)=(ended.order_id,ended.addon_id)
        WHERE ended.order_id=sponsor.id AND ended.kind='monthly' AND to_char(e.last_month,'YYYY-MM')<charge.period
      ),0)
    ORDER BY charge.period DESC, charge.settled_at DESC
    LIMIT 1
  ) paid ON true
  WHERE a.kind='monthly' AND a.quantity=1 AND a.addon_id IN ('pace-fast','pace-medium','pace-slow')
    AND (sponsor.internal_funding_workspace=workspace OR paid.period IS NOT NULL)
    AND NOT EXISTS (SELECT 1 FROM public.portal_addon_ends e
      WHERE (e.order_id,e.addon_id)=(a.order_id,a.addon_id) AND e.last_month<sponsor.month)
  ORDER BY array_position(ARRAY['pace-fast','pace-medium','pace-slow'],a.addon_id),
           paid.period DESC,paid.settled_at DESC,sponsor.id COLLATE "C"
  LIMIT 1
$$;

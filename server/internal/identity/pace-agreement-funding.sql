-- Resolve pricing for the same month as the charge. Dates in the agreement
-- history are month-start dates, while billing periods use their YYYY-MM labels.
CREATE FUNCTION public.portal_pace_pricing(paying_order text, bill_month text, observed_at timestamptz)
RETURNS TABLE (addon_id text, gross_minor bigint)
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
  WITH addons AS (
    SELECT a.addon_id,a.quantity,a.unit_minor,
           a.addon_id IN ('pace-fast','pace-medium','pace-slow') AS is_pace,
           coalesce(to_char(e.last_month,'YYYY-MM')<bill_month,false) AS ended
    FROM public.portal_order_addons a
    LEFT JOIN public.portal_addon_ends e ON (e.order_id,e.addon_id)=(a.order_id,a.addon_id)
    WHERE a.order_id=paying_order AND a.kind='monthly'
  ), original_pace AS (
    SELECT a.addon_id FROM addons a WHERE a.is_pace AND a.quantity=1 AND NOT a.ended
    ORDER BY array_position(ARRAY['pace-fast','pace-medium','pace-slow'],a.addon_id)
    LIMIT 1
  ), amendment AS (
    SELECT p.addon_id,p.addon_minor
    FROM public.portal_pace_changes p
    WHERE p.order_id=paying_order AND p.accepted_at<=observed_at
      AND to_char(p.effective_month,'YYYY-MM')<=bill_month
      AND NOT EXISTS (
        SELECT 1 FROM public.portal_pace_withdrawals w WHERE w.change_id=p.id AND w.withdrawn_at<=observed_at
      )
    ORDER BY p.accepted_at DESC,p.id COLLATE "C" DESC
    LIMIT 1
  )
  SELECT nullif(coalesce(change.addon_id,original.addon_id),'pace-none'),
         (o.monthly_minor - coalesce((
           SELECT sum(a.unit_minor*a.quantity) FROM addons a
           WHERE a.ended OR (change.addon_id IS NOT NULL AND a.is_pace)
         ),0) + coalesce(change.addon_minor,0))::bigint
  FROM public.portal_orders o
  LEFT JOIN amendment change ON true
  LEFT JOIN original_pace original ON true
  WHERE o.id=paying_order
$$;

REVOKE ALL ON FUNCTION public.portal_pace_pricing(text,text,timestamptz) FROM PUBLIC;

-- A grace period can keep paying for a continuing Pace. It cannot grant an
-- upgraded tier before the customer pays the invoice for that tier.
CREATE OR REPLACE FUNCTION public.portal_pace_funding(feature text, workspace text, at_time timestamptz)
RETURNS TABLE (tier text, payment_order text, period text)
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
  WITH order_periods AS (
    SELECT o.id,o.internal_funding_workspace,o.company_test_checkout,o.monthly_from,
           date_trunc('month', at_time AT TIME ZONE
             CASE WHEN o.collection='card' OR o.company_test_checkout THEN 'UTC' ELSE 'Europe/Copenhagen' END)::date AS month
    FROM public.portal_orders o
    WHERE o.client_id=workspace AND o.monthly_minor>0 AND o.placed_at<=at_time
      AND NOT EXISTS (SELECT 1 FROM public.portal_order_withdrawals w WHERE w.order_id=o.id)
      AND NOT EXISTS (SELECT 1 FROM public.portal_card_cancellations x WHERE x.order_id=o.id AND x.cancel_at<=at_time)
  ), active_orders AS (
    SELECT o.* FROM order_periods o
    WHERE o.monthly_from<=o.month
      AND (NOT o.company_test_checkout OR EXISTS (
        SELECT 1 FROM public.portal_company_stripe_checkouts c
        JOIN public.portal_company_stripe_invoices i ON i.session_id=c.session_id AND i.billing_month=o.month
        WHERE c.order_id=o.id AND c.purpose='monthly' AND c.state='paid' AND i.paid_at<=at_time
      ))
      AND NOT EXISTS (SELECT 1 FROM public.portal_order_ends e WHERE e.order_id=o.id AND e.last_month<o.month)
  ), linked_project AS (
    SELECT project.internal_funding_workspace
    FROM active_orders project
    JOIN public.portal_requests f ON (f.project_order_id,f.client_id)=(project.id,workspace)
    LEFT JOIN public.portal_workspace_settings s ON s.workspace_id=f.client_id
    LEFT JOIN public.portal_request_closures c ON (c.request_id,c.client_id)=(f.id,f.client_id)
    WHERE f.id=feature AND f.submitted_at<=at_time AND s.closed_at IS NULL AND c.request_id IS NULL
  )
  SELECT substr(current_price.addon_id,6), sponsor.id, coalesce(paid.period,to_char(sponsor.month,'YYYY-MM'))
  FROM linked_project project
  JOIN active_orders sponsor ON sponsor.internal_funding_workspace IS NOT DISTINCT FROM project.internal_funding_workspace
  CROSS JOIN LATERAL public.portal_pace_pricing(sponsor.id,to_char(sponsor.month,'YYYY-MM'),at_time) current_price
  LEFT JOIN LATERAL (
    SELECT charge.period,charge.settled_at
    FROM public.portal_order_charges charge
    CROSS JOIN LATERAL public.portal_pace_pricing(sponsor.id,charge.period,at_time) billed
    WHERE sponsor.internal_funding_workspace IS NULL AND charge.order_id=sponsor.id
      AND charge.state='settled' AND charge.settled_at<=at_time AND nullif(btrim(charge.provider_ref),'') IS NOT NULL
      AND charge.period>=to_char(sponsor.monthly_from,'YYYY-MM')
      AND (charge.period=to_char(sponsor.month,'YYYY-MM') OR
           (extract(day FROM at_time AT TIME ZONE 'Europe/Copenhagen') <= 14
            AND charge.period=to_char(sponsor.month-interval '1 month','YYYY-MM')))
      AND NOT EXISTS (SELECT 1 FROM public.portal_charge_reversals r WHERE r.order_id=sponsor.id
        AND r.period IN (charge.period,to_char(sponsor.month,'YYYY-MM')))
      AND billed.addon_id=current_price.addon_id AND billed.gross_minor=charge.gross_minor
    ORDER BY charge.period DESC, charge.settled_at DESC
    LIMIT 1
  ) paid ON true
  WHERE current_price.addon_id IN ('pace-fast','pace-medium','pace-slow')
    AND (sponsor.internal_funding_workspace=workspace OR paid.period IS NOT NULL)
  ORDER BY array_position(ARRAY['pace-fast','pace-medium','pace-slow'],current_price.addon_id),
           paid.period DESC,paid.settled_at DESC,sponsor.id COLLATE "C"
  LIMIT 1
$$;

-- Paid Pace belongs to the feature's workspace. The linked project still has
-- to bill monthly even when a different order in the workspace pays for Pace.
CREATE FUNCTION public.portal_pace_funding(feature text, workspace text, at_time timestamptz)
RETURNS TABLE (tier text, payment_order text, period text)
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
  WITH periods AS (
    SELECT date_trunc('month', at_time AT TIME ZONE 'Europe/Copenhagen')::date AS local_month,
           date_trunc('month', at_time AT TIME ZONE 'UTC')::date AS card_month,
           extract(day FROM at_time AT TIME ZONE 'Europe/Copenhagen') <= 14 AS within_grace
  ),
  billed_orders AS (
    SELECT o.id, o.monthly_minor, o.monthly_from, p.within_grace,
           CASE WHEN o.collection='card' THEN p.card_month ELSE p.local_month END AS charge_month
    FROM public.portal_orders o CROSS JOIN periods p
    WHERE o.client_id=workspace AND o.monthly_minor>0 AND o.placed_at<=at_time
      AND o.monthly_from<=CASE WHEN o.collection='card' THEN p.card_month ELSE p.local_month END
      AND NOT EXISTS (SELECT 1 FROM public.portal_order_withdrawals w WHERE w.order_id=o.id)
      AND NOT EXISTS (SELECT 1 FROM public.portal_order_ends e WHERE e.order_id=o.id AND e.last_month<p.local_month)
      AND NOT EXISTS (SELECT 1 FROM public.portal_card_cancellations x WHERE x.order_id=o.id AND x.cancel_at<=at_time)
  ),
  requested_feature AS (
    SELECT 1 FROM public.portal_requests f JOIN billed_orders project ON project.id=f.project_order_id
    WHERE f.id=feature AND f.client_id=workspace AND f.submitted_at<=at_time
      AND NOT EXISTS (SELECT 1 FROM public.portal_workspace_settings s WHERE s.workspace_id=f.client_id AND s.closed_at IS NOT NULL)
      AND NOT EXISTS (SELECT 1 FROM public.portal_request_closures c WHERE (c.request_id,c.client_id)=(f.id,f.client_id))
  )
  SELECT substr(a.addon_id,6), sponsor.id, c.period
  FROM requested_feature CROSS JOIN billed_orders sponsor
  JOIN public.portal_order_addons a ON a.order_id=sponsor.id
  JOIN public.portal_order_charges c ON c.order_id=sponsor.id
  WHERE a.kind='monthly' AND a.quantity=1 AND a.addon_id IN ('pace-fast','pace-medium','pace-slow')
    AND c.state='settled' AND c.settled_at<=at_time AND nullif(btrim(c.provider_ref),'') IS NOT NULL
    AND c.period>=to_char(sponsor.monthly_from,'YYYY-MM')
    AND (c.period=to_char(sponsor.charge_month,'YYYY-MM') OR
         (sponsor.within_grace AND c.period=to_char(sponsor.charge_month-interval '1 month','YYYY-MM')))
    AND NOT EXISTS (SELECT 1 FROM public.portal_addon_ends e
      WHERE (e.order_id,e.addon_id)=(a.order_id,a.addon_id) AND e.last_month<sponsor.charge_month)
    -- A reversal this month stops work even if last month's payment would otherwise extend it.
    AND NOT EXISTS (SELECT 1 FROM public.portal_charge_reversals r WHERE r.order_id=sponsor.id
      AND r.period IN (c.period,to_char(sponsor.charge_month,'YYYY-MM')))
    -- Reconstruct the applicable accepted total from the order's captured prices.
    AND c.gross_minor=sponsor.monthly_minor-coalesce((
      SELECT sum(ended.unit_minor*ended.quantity)
      FROM public.portal_order_addons ended
      JOIN public.portal_addon_ends e ON (e.order_id,e.addon_id)=(ended.order_id,ended.addon_id)
      WHERE ended.order_id=sponsor.id AND ended.kind='monthly' AND to_char(e.last_month,'YYYY-MM')<c.period
    ),0)
  ORDER BY array_position(ARRAY['pace-fast','pace-medium','pace-slow'],a.addon_id),
           c.period DESC,c.settled_at DESC,sponsor.id COLLATE "C"
  LIMIT 1
$$;

REVOKE ALL ON FUNCTION public.portal_pace_funding(text,text,timestamptz) FROM PUBLIC;

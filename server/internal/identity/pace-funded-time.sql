-- Sum elapsed work by its recorded payment period, including work admitted
-- during the following month's grace period. Return no lease or actor detail.
CREATE FUNCTION public.portal_pace_funded_time(workspace text, charge_month text)
RETURNS TABLE(payment_order text, pace_addon text, worked bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
  SELECT l.order_id,l.addon_id,
         (sum(extract(epoch FROM least(coalesce(l.released_at,l.expires_at),statement_timestamp())-l.acquired_at))*1000000)::bigint
  FROM public.portal_work_leases l
  JOIN public.portal_orders o ON o.id=l.order_id AND o.client_id=l.client_id
  JOIN public.portal_order_charges c ON (c.order_id,c.period)=(l.order_id,l.charge_period)
  WHERE l.client_id=workspace AND l.class='pace' AND l.charge_period=charge_month
    AND c.state='settled' AND c.settled_at<=l.acquired_at AND l.acquired_at<statement_timestamp()
    AND NOT EXISTS (SELECT 1 FROM public.portal_charge_reversals r WHERE (r.order_id,r.period)=(c.order_id,c.period))
  GROUP BY l.order_id,l.addon_id
$$;

REVOKE ALL ON FUNCTION public.portal_pace_funded_time(text,text) FROM PUBLIC;

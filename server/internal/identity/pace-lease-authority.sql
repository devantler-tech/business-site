-- Limit a new window to the next instant when time alone can change the funding.
-- Both monthly calendars matter until the next selection is made.
CREATE FUNCTION public.portal_pace_work_authority(feature text, workspace text, judged_at timestamptz)
RETURNS TABLE(repository text, order_id text, addon_id text, charge_period text, ends_at timestamptz)
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
WITH months AS (
  SELECT date_trunc('month',judged_at AT TIME ZONE 'Europe/Copenhagen') AS local_month,
         date_trunc('month',judged_at AT TIME ZONE 'UTC') AS utc_month
)
SELECT eligible.repository,eligible.payment_order,'pace-'||eligible.tier,eligible.period,
  least((months.local_month+interval '1 month') AT TIME ZONE 'Europe/Copenhagen',
        (months.utc_month+interval '1 month') AT TIME ZONE 'UTC',
        CASE WHEN grace.ends_at>judged_at THEN grace.ends_at END,
        (SELECT min(c.cancel_at) FROM public.portal_card_cancellations c
           WHERE c.order_id IN (f.project_order_id,eligible.payment_order)))
FROM public.portal_pace_work_candidate(feature,workspace,judged_at) eligible
JOIN public.portal_requests f ON (f.id,f.client_id)=(feature,workspace)
CROSS JOIN months
CROSS JOIN LATERAL (SELECT (months.local_month+interval '14 days') AT TIME ZONE 'Europe/Copenhagen' AS ends_at) grace
$$;
REVOKE ALL ON FUNCTION public.portal_pace_work_authority(text,text,timestamptz) FROM PUBLIC;

-- A turn keeps the original repository and funding. A different sponsor or
-- charge period competes for a new turn through the normal queue.
CREATE FUNCTION public.portal_work_pace_lease_end(held_lease public.portal_work_leases, judged_at timestamptz)
RETURNS timestamptz LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
SELECT a.ends_at FROM public.portal_pace_work_authority(held_lease.request_id,held_lease.client_id,judged_at) a
WHERE held_lease.class='pace'
  AND (a.repository,a.order_id,a.addon_id,a.charge_period)=
      (held_lease.repository,held_lease.order_id,held_lease.addon_id,held_lease.charge_period)
$$;
REVOKE ALL ON FUNCTION public.portal_work_pace_lease_end(public.portal_work_leases,timestamptz) FROM PUBLIC;

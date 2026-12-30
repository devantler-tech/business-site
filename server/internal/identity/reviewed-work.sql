-- A reported fault is its own item. Keep the customer's request as its
-- identity throughout holds, edits and turns. Existing operator tasks keep
-- their authorization and composite foreign key.
ALTER TABLE public.portal_work_leases
  ADD COLUMN review_event bigint,
  ADD COLUMN hosting_period text,
  ADD COLUMN hosting_revision integer,
  DROP CONSTRAINT portal_work_lease_class,
  ADD CONSTRAINT portal_work_lease_class CHECK (
    class IN ('project','maintenance','pace')
    AND num_nonnulls(approval_id,approval_generation)=CASE WHEN class='project' THEN 2 ELSE 0 END
    AND (class='maintenance')=(authorization_id IS NOT NULL OR hosting_period IS NOT NULL)
    AND (hosting_period IS NULL)=(hosting_revision IS NULL)
    AND (hosting_period IS NULL OR (authorization_id IS NULL AND review_event IS NOT NULL))
    AND (review_event IS NULL OR class='pace' OR hosting_period IS NOT NULL)
    AND num_nonnulls(order_id,addon_id,charge_period)=CASE WHEN class='pace' THEN 3 ELSE 0 END);

-- A stopped review remains stopped across text edits. Only the maintainer's
-- answer can reopen the request. A new text then needs its own review.
CREATE FUNCTION public.portal_reviewed_work(item text, workspace text, choice text)
RETURNS TABLE(event_id bigint, reviewer text, project text, agreement text, reviewed_at timestamptz)
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
SELECT e.seq,e.reviewer,a.project,a.agreement,e.recorded_at
FROM public.portal_work_events e
CROSS JOIN LATERAL public.portal_review_agreement(item,workspace) a
WHERE (e.request_id,e.client_id,e.reviewed_class,e.reviewed_revision,e.reviewed_acceptance)=
  (item,workspace,choice,public.portal_request_text_revision(item,workspace),a.agreement)
$$;
REVOKE ALL ON FUNCTION public.portal_reviewed_work(text,text,text) FROM PUBLIC;

-- Use the same governing hosting revision as an included task. A different
-- revision ends the turn. No new price, service period or consent is inferred.
CREATE FUNCTION public.portal_reported_fix(item text, workspace text, at_time timestamptz)
RETURNS TABLE(event_id bigint, reviewer text, repository text, period text, revision integer,
  ends_at timestamptz, state text, reviewed_at timestamptz)
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
SELECT x.event_id,x.reviewer,public.portal_work_repository(x.project,workspace),h.period_id::text,h.revision,
  least(r.ends_at,c.cancel_at,(m.month+interval '1 month') AT TIME ZONE m.zone),
  public.portal_maintenance_authority(x.project,workspace,h.period_id,h.revision,r.operator_incarnation,at_time),x.reviewed_at
FROM public.portal_reviewed_work(item,workspace,'fix') x
JOIN public.portal_orders o ON (o.request_id,o.client_id,o.acceptance_id)=(x.project,workspace,x.agreement)
JOIN public.portal_hosting_period_heads h ON (h.request_id,h.client_id)=(x.project,workspace)
JOIN public.portal_hosting_period_revisions r ON (r.request_id,r.client_id,r.period_id,r.revision,r.acceptance_id)=
  (h.request_id,h.client_id,h.period_id,h.revision,x.agreement)
CROSS JOIN LATERAL (SELECT CASE WHEN o.collection='card' OR o.company_test_checkout THEN 'UTC' ELSE 'Europe/Copenhagen' END AS zone) z
CROSS JOIN LATERAL (SELECT z.zone,date_trunc('month',at_time AT TIME ZONE z.zone) AS month) m
LEFT JOIN public.portal_order_ends e ON e.order_id=o.id
LEFT JOIN public.portal_card_cancellations c ON c.order_id=o.id
WHERE r.starts_at<=at_time AND at_time<r.ends_at
  AND (c.cancel_at IS NULL OR at_time<c.cancel_at) AND (e.last_month IS NULL OR e.last_month>=m.month)
  AND NOT EXISTS (SELECT 1 FROM public.portal_charge_reversals d
    WHERE d.order_id=o.id AND d.period=to_char(m.month,'YYYY-MM'))
$$;
REVOKE ALL ON FUNCTION public.portal_reported_fix(text,text,timestamptz) FROM PUBLIC;

-- Match the facts of an existing turn even when the caller can see the
-- replacement agreement or the new text. The reviewer cannot take the job.
CREATE FUNCTION public.portal_reported_fix_current(held public.portal_work_leases, at_time timestamptz)
RETURNS boolean LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
SELECT EXISTS (
  SELECT 1 FROM public.portal_reported_fix(held.request_id,held.client_id,at_time) f
  WHERE (f.event_id,f.repository,f.period,f.revision,f.state)=
    (held.review_event,held.repository,held.hosting_period,held.hosting_revision,'valid')
    AND f.reviewer<>held.actor_key)
$$;
REVOKE ALL ON FUNCTION public.portal_reported_fix_current(public.portal_work_leases,timestamptz) FROM PUBLIC;

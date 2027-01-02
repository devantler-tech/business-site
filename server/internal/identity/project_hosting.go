package identity

// Hosting is free from the order until the first bill. A withdrawal ends it
// immediately. Otherwise the last month runs to the order's own renewal.
// A new order can carry the same project across that boundary (BILLING.md).
// Join only continuous periods for the same workspace and current repository.
// A gap, a matching title or an unrelated order cannot revive old content.
const projectHosting = `periods AS NOT MATERIALIZED (
 SELECT o.id AS order_id,o.request_id,o.client_id,o.placed_at,o.monthly_minor,
  (SELECT t.repository FROM portal_work_targets t WHERE (t.request_id,t.client_id)=(o.request_id,o.client_id)
   ORDER BY t.seq DESC LIMIT 1) AS repository,
  least((SELECT w.withdrawn_at FROM portal_order_withdrawals w WHERE w.order_id=o.id),
        (SELECT (e.last_month+interval '1 month') AT TIME ZONE
         (CASE WHEN ` + renewsInUTC + ` THEN 'UTC' ELSE 'Europe/Copenhagen' END)
         FROM ` + effectiveOrderEnds + ` e WHERE e.order_id=o.id)) AS ends_at
 FROM portal_orders o
), hosting AS (
 SELECT p.order_id,p.request_id,p.client_id,p.repository,p.monthly_minor,
  CASE WHEN p.ends_at IS NULL OR p.ends_at<=p.placed_at OR p.monthly_minor=0 OR p.repository IS NULL THEN p.ends_at
  ELSE (SELECT upper(span) FROM unnest((
    SELECT range_agg(tstzrange(r.placed_at,r.ends_at,'[)')) FROM periods r
    WHERE r.client_id=p.client_id AND r.repository=p.repository AND r.monthly_minor>0
     AND (r.ends_at IS NULL OR r.ends_at>r.placed_at)
   )) AS span WHERE span @> p.placed_at) END AS ends_at
 FROM periods p
)`

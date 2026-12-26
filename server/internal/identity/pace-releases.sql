-- One operator release per pace feature (#889, ADR 0032). It says that the operator
-- has read this text and lets the queue serve it. It approves no price and no size, so
-- it names neither the order nor the Pace: every claim judges those for itself.
CREATE TABLE public.portal_pace_releases (
  seq bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  request_id text NOT NULL,
  client_id text NOT NULL,
  submission_key public.portal_consent_key NOT NULL,
  request_revision integer NOT NULL CHECK (request_revision >= 0),
  work_event bigint NOT NULL CHECK (work_event >= 0),
  hosting_assessment text NOT NULL CHECK (hosting_assessment='unchanged'),
  operator_issuer text NOT NULL,
  operator_subject text NOT NULL,
  operator_incarnation uuid NOT NULL,
  recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  UNIQUE (request_id,submission_key),
  FOREIGN KEY (request_id,client_id) REFERENCES public.portal_requests(id,client_id) ON DELETE CASCADE
);
REVOKE ALL ON public.portal_pace_releases FROM PUBLIC;

CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed
    AFTER INSERT OR UPDATE OR DELETE ON public.portal_pace_releases
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION public.portal_record_work_queue_revision();

-- The text that a release is for: 0 is the request as it was first sent.
CREATE FUNCTION public.portal_request_text_revision(feature text, workspace text) RETURNS integer
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
SELECT coalesce(max(v.revision),0) FROM public.portal_request_revisions v WHERE (v.request_id,v.client_id)=(feature,workspace)
$$;
REVOKE ALL ON FUNCTION public.portal_request_text_revision(text,text) FROM PUBLIC;

-- A resume only lifts a work hold. It cannot stand in for the customer's
-- acceptance of a higher hosting price. There is no such acceptance path here.
CREATE FUNCTION public.portal_pace_hosting_clear(feature text, workspace text) RETURNS boolean
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
SELECT NOT EXISTS (
  SELECT 1 FROM public.portal_work_events e
  WHERE (e.request_id,e.client_id)=(feature,workspace) AND e.authorization_id IS NULL
    AND e.kind='held' AND e.reason='hosting-price'
)
$$;
REVOKE ALL ON FUNCTION public.portal_pace_hosting_clear(text,text) FROM PUBLIC;

-- When the feature was released, or null once it has another text or the operator
-- who read it is no longer one. Only the latest release counts.
CREATE FUNCTION public.portal_pace_released_at(feature text, workspace text) RETURNS timestamptz
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
SELECT CASE WHEN r.request_revision=public.portal_request_text_revision(feature,workspace)
    AND r.hosting_assessment='unchanged' AND public.portal_pace_hosting_clear(feature,workspace)
    AND EXISTS (
      SELECT 1 FROM public.portal_memberships m
      WHERE (m.incarnation,m.issuer,m.subject,m.role)=(r.operator_incarnation,r.operator_issuer,r.operator_subject,'operator') AND NOT m.revoked
    ) THEN r.recorded_at END
FROM public.portal_pace_releases r
WHERE (r.request_id,r.client_id)=(feature,workspace)
ORDER BY r.seq DESC LIMIT 1
$$;
REVOKE ALL ON FUNCTION public.portal_pace_released_at(text,text) FROM PUBLIC;

-- The newest text of a feature that the operator has read. A worker is shown this one
-- when the customer edits the request during a turn. Null when nobody released it.
CREATE FUNCTION public.portal_pace_read_revision(feature text) RETURNS integer
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
SELECT r.request_revision FROM public.portal_pace_releases r WHERE r.request_id=feature ORDER BY r.seq DESC LIMIT 1
$$;
REVOKE ALL ON FUNCTION public.portal_pace_read_revision(text) FROM PUBLIC;

-- The candidates, the claim, every renewal and the readiness report judge a feature
-- through this function, so each of them now needs the release as well.
CREATE OR REPLACE FUNCTION public.portal_pace_work_candidate(feature text, workspace text, at_time timestamptz)
RETURNS TABLE(repository text, payment_order text, tier text, period text, first_approval timestamptz)
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
SELECT target.repository, funding.payment_order, funding.tier, funding.period,
  (SELECT min(a.decided_at) FROM public.portal_work_approvals a
    WHERE (a.request_id,a.client_id)=(project.request_id,project.client_id))
FROM public.portal_requests f
JOIN public.portal_orders project ON (project.id,project.client_id)=(f.project_order_id,f.client_id)
CROSS JOIN LATERAL public.portal_pace_funding(f.id,f.client_id,at_time) funding
CROSS JOIN LATERAL (SELECT public.portal_work_repository(project.request_id,project.client_id) AS repository) target
WHERE (f.id,f.client_id)=(feature,workspace)
  AND target.repository IS NOT NULL
  AND public.portal_work_item_open('pace',f.id,f.client_id,NULL) IS TRUE
  AND public.portal_pace_released_at(f.id,f.client_id) IS NOT NULL
$$;

-- What the one order needs to know about the pace that pays for a feature. It is
-- volatile, so it reads after the candidates it is joined to and never from an older
-- snapshot. The price is the pace's share of the month's bill. It is already without
-- VAT when net is true. A month counts as paid without a break when it was paid
-- before the days of grace ended.
CREATE FUNCTION public.portal_pace_work_facts(feature text, at_time timestamptz)
RETURNS TABLE(tier text, price_minor bigint, net boolean, paid_since timestamptz, month text, worked bigint)
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
WITH RECURSIVE chosen AS (
  SELECT o.id,o.client_id,o.monthly_minor,o.vat_treatment,o.placed_at,o.monthly_from,o.internal_funding_workspace,funding.tier,funding.period,
    to_char(at_time AT TIME ZONE CASE WHEN o.collection='card' OR o.company_test_checkout THEN 'UTC' ELSE 'Europe/Copenhagen' END,'YYYY-MM') AS bill_month
  FROM public.portal_requests q
  CROSS JOIN LATERAL public.portal_pace_funding(q.id,q.client_id,at_time) funding
  JOIN public.portal_orders o ON (o.id,o.client_id)=(funding.payment_order,q.client_id)
  WHERE q.id=feature
),
paid AS (
  SELECT c.period,to_char(to_date(c.period,'YYYY-MM')-interval '1 month','YYYY-MM') AS previous,c.settled_at,
    c.settled_at<(to_date(c.period,'YYYY-MM')::timestamp+interval '14 days') AT TIME ZONE 'Europe/Copenhagen' AS in_time
  FROM chosen JOIN public.portal_order_charges c ON c.order_id=chosen.id
  CROSS JOIN LATERAL public.portal_pace_pricing(chosen.id,c.period,at_time) price
  WHERE c.period ~ '^[0-9]{4}-(0[1-9]|1[0-2])$' AND c.state='settled' AND c.settled_at<=at_time
    -- The bill that portal_pace_funding accepts: a month billed for an upgrade that was
    -- withdrawn since still pays for the earlier Pace.
    AND price.addon_id IS NOT NULL AND (price.gross_minor=c.gross_minor OR (price.gross_minor<c.gross_minor AND EXISTS (
      SELECT 1 FROM public.portal_pace_agreements p JOIN public.portal_pace_withdrawals w ON w.change_id=p.id
      WHERE p.order_id=chosen.id AND p.early_start_at IS NOT NULL AND w.withdrawn_at<=at_time
        AND to_char(p.effective_month,'YYYY-MM')<=c.period)))
    AND NOT EXISTS (SELECT 1 FROM public.portal_charge_reversals r WHERE (r.order_id,r.period)=(c.order_id,c.period))
),
unbroken AS (
  SELECT paid.* FROM paid JOIN chosen USING (period)
  UNION ALL
  SELECT earlier.* FROM unbroken JOIN paid earlier ON unbroken.in_time AND earlier.period=unbroken.previous
)
SELECT chosen.tier,
  price.gross_minor-chosen.monthly_minor+coalesce((
    SELECT sum(a.unit_minor*a.quantity) FROM public.portal_order_addons a
    LEFT JOIN public.portal_addon_ends e ON (e.order_id,e.addon_id)=(a.order_id,a.addon_id)
    WHERE a.order_id=chosen.id AND a.kind='monthly'
      AND (a.addon_id IN ('pace-fast','pace-medium','pace-slow') OR to_char(e.last_month,'YYYY-MM')<chosen.bill_month)
  ),0)::bigint,
  chosen.vat_treatment='eu-reverse',
  -- An internal order has no charges. Its pace counts from its first month.
  CASE WHEN chosen.internal_funding_workspace IS NOT NULL
    THEN greatest(chosen.placed_at,chosen.monthly_from::timestamp AT TIME ZONE 'Europe/Copenhagen')
    ELSE coalesce((SELECT min(u.settled_at) FROM unbroken u),
      (SELECT c.settled_at FROM public.portal_order_charges c WHERE (c.order_id,c.period)=(chosen.id,chosen.period))) END,
  local.month,
  coalesce((SELECT t.worked FROM public.portal_work_time(local.month) t WHERE t.client_id=chosen.client_id AND t.class='pace'),0)
FROM chosen
CROSS JOIN LATERAL public.portal_pace_pricing(chosen.id,chosen.bill_month,at_time) price
CROSS JOIN LATERAL (SELECT to_char(at_time AT TIME ZONE 'Europe/Copenhagen','YYYY-MM') AS month) local
$$;
REVOKE ALL ON FUNCTION public.portal_pace_work_facts(text,timestamptz) FROM PUBLIC;

-- What the operator's page shows about one feature: when it was released, if that
-- still holds, and whether it can be released now.
CREATE FUNCTION public.portal_pace_release_state(
  feature text, actor_issuer text, actor_subject text, actor_incarnation uuid
) RETURNS TABLE(released_at timestamptz, releasable boolean, hosting_clear boolean)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
SELECT public.portal_pace_released_at(f.id,f.client_id),
  funding.payment_order IS NOT NULL AND public.portal_work_item_open('pace',f.id,f.client_id,NULL)
    AND public.portal_pace_hosting_clear(f.id,f.client_id),
  public.portal_pace_hosting_clear(f.id,f.client_id)
FROM public.portal_requests f
LEFT JOIN LATERAL public.portal_pace_funding(f.id,f.client_id,clock_timestamp()) funding ON true
WHERE f.id=feature AND f.project_order_id IS NOT NULL
  AND EXISTS (
    SELECT 1 FROM public.portal_memberships m
    WHERE (m.incarnation,m.issuer,m.subject,m.role)=(actor_incarnation,actor_issuer,actor_subject,'operator') AND NOT m.revoked
  )
$$;
REVOKE ALL ON FUNCTION public.portal_pace_release_state(text,text,text,uuid) FROM PUBLIC;

-- The operator names the text and the latest event that the page showed. Both are
-- compared under the slot that every claim takes.
CREATE FUNCTION public.portal_release_pace_feature(
  feature text, actor_issuer text, actor_subject text, actor_incarnation uuid,
  seen bigint, read_revision integer, release_key text, hosting text
) RETURNS text LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
  workspace text;
  saved public.portal_pace_releases;
BEGIN
  IF current_setting('transaction_isolation')<>'read committed'
    OR NOT coalesce(release_key ~ '^[A-Z2-7]{26}$' AND read_revision>=0 AND seen>=0
      AND hosting='unchanged',false) THEN RETURN 'conflict'; END IF;
  PERFORM 1 FROM public.portal_memberships m
    WHERE (m.incarnation,m.issuer,m.subject,m.role)=(actor_incarnation,actor_issuer,actor_subject,'operator') AND NOT m.revoked FOR SHARE;
  IF NOT FOUND THEN RETURN 'denied'; END IF;
  SELECT f.client_id INTO workspace FROM public.portal_requests f WHERE f.id=feature AND f.project_order_id IS NOT NULL;
  IF NOT FOUND THEN RETURN 'missing'; END IF;
  PERFORM public.portal_lock_work_slot(feature,workspace,NULL,NULL);
  IF public.portal_request_text_revision(feature,workspace)<>read_revision
    OR NOT public.portal_pace_hosting_clear(feature,workspace) THEN RETURN 'conflict'; END IF;
  SELECT r.* INTO saved FROM public.portal_pace_releases r WHERE (r.request_id,r.submission_key)=(feature,release_key);
  IF FOUND THEN
    RETURN CASE WHEN (saved.request_revision,saved.work_event,saved.hosting_assessment,saved.operator_issuer,saved.operator_subject,saved.operator_incarnation)
      IS NOT DISTINCT FROM (read_revision,seen,hosting,actor_issuer,actor_subject,actor_incarnation) THEN 'recorded' ELSE 'conflict' END;
  END IF;
  IF public.portal_work_latest_event(feature,workspace,NULL) IS DISTINCT FROM seen
    OR public.portal_work_item_open('pace',feature,workspace,NULL) IS NOT TRUE THEN RETURN 'conflict'; END IF;
  PERFORM 1 FROM public.portal_pace_funding(feature,workspace,clock_timestamp());
  IF NOT FOUND THEN RETURN 'conflict'; END IF;
  INSERT INTO public.portal_pace_releases(request_id,client_id,submission_key,request_revision,work_event,hosting_assessment,
      operator_issuer,operator_subject,operator_incarnation)
    VALUES(feature,workspace,release_key,read_revision,seen,hosting,actor_issuer,actor_subject,actor_incarnation);
  RETURN 'recorded';
END;
$$;
REVOKE ALL ON FUNCTION public.portal_release_pace_feature(text,text,text,uuid,bigint,integer,text,text) FROM PUBLIC;

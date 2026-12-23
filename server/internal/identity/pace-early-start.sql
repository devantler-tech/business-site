-- Pace starts at the next renewal after its project is complete.
-- The buyer expressly asks for that start, so the withdrawal period no longer
-- delays it. Existing agreements keep the start they were sold with.
ALTER TABLE public.portal_pace_agreements
  ADD COLUMN early_start_at timestamptz,
  ADD CONSTRAINT paid_pace_early_start CHECK (early_start_at IS NULL OR (notice_required AND early_start_at=accepted_at));

-- A withdrawn change has to be undone at Stripe, also when its confirmation was
-- lost, so this refers to the intent and not to a confirmed application. The
-- renewal month is fixed with the withdrawal, so a retry repeats one request.
CREATE TABLE public.portal_card_pace_reversions (
  change_id text PRIMARY KEY REFERENCES public.portal_card_pace_intents(change_id) ON DELETE CASCADE,
  renew_month date NOT NULL CHECK (extract(day FROM renew_month) = 1)
);
CREATE TABLE public.portal_card_pace_reversion_applications (
  change_id text PRIMARY KEY REFERENCES public.portal_card_pace_reversions(change_id) ON DELETE CASCADE,
  applied_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
REVOKE ALL ON public.portal_card_pace_reversions,public.portal_card_pace_reversion_applications FROM PUBLIC;

CREATE OR REPLACE VIEW public.portal_pace_changes WITH (security_invoker = true) AS
  SELECT p.id,p.order_id,p.addon_id,p.addon_minor,p.monthly_minor,
         CASE WHEN p.early_start_at IS NULL THEN coalesce(n.effective_month,p.effective_month) ELSE p.effective_month END AS effective_month,p.accepted_at,
         p.issuer,p.subject,p.lang,p.review_sha256,p.terms_sha256,p.recipient,p.mail_subject,p.mail_body
  FROM public.portal_pace_agreements p
  LEFT JOIN public.portal_pace_notice_receipts n ON p.notice_required AND n.change_id=p.id
  WHERE NOT p.notice_required OR (
    (p.early_start_at IS NOT NULL OR n.withdrawal_ends_at<=statement_timestamp())
    AND EXISTS (SELECT 1 FROM public.portal_orders o WHERE o.id=p.order_id AND o.collection='invoice')
  );

-- An early start needs no receipt: it counts from its agreed month, whatever
-- month a receipt stored by an earlier release names. Other new
-- purchases still count only once the acknowledged withdrawal period has ended.
CREATE OR REPLACE FUNCTION public.portal_pace_pricing(paying_order text, bill_month text, observed_at timestamptz)
RETURNS TABLE (addon_id text, gross_minor bigint)
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
  WITH amendment AS (
    SELECT p.addon_id,p.addon_minor
    FROM public.portal_pace_agreements p
    LEFT JOIN public.portal_pace_notice_receipts n ON n.change_id=p.id
    LEFT JOIN public.portal_pace_withdrawals w ON w.change_id=p.id AND w.withdrawn_at<=observed_at
    WHERE p.order_id=paying_order AND p.accepted_at<=observed_at AND w.change_id IS NULL
      AND (NOT p.notice_required OR p.early_start_at IS NOT NULL OR
        (n.acknowledged_at<=observed_at AND n.withdrawal_ends_at<=observed_at))
      AND to_char(CASE WHEN p.early_start_at IS NULL THEN coalesce(n.effective_month,p.effective_month) ELSE p.effective_month END,'YYYY-MM')<=bill_month
    ORDER BY p.accepted_at DESC,p.id COLLATE "C" DESC
    LIMIT 1
  )
  SELECT nullif(coalesce(change.addon_id,monthly.original_pace),'pace-none'),
         (o.monthly_minor - coalesce(monthly.excluded_minor,0) + coalesce(change.addon_minor,0))::bigint
  FROM public.portal_orders o
  LEFT JOIN amendment change ON true
  CROSS JOIN LATERAL (
    SELECT
      (array_agg(a.addon_id ORDER BY array_position(ARRAY['pace-fast','pace-medium','pace-slow'],a.addon_id))
        FILTER (WHERE item.is_pace AND a.quantity=1 AND NOT item.ended))[1] AS original_pace,
      sum(a.unit_minor*a.quantity) FILTER (
        WHERE item.ended OR (change.addon_id IS NOT NULL AND item.is_pace)
      ) AS excluded_minor
    FROM public.portal_order_addons a
    LEFT JOIN public.portal_addon_ends e ON (e.order_id,e.addon_id)=(a.order_id,a.addon_id)
    CROSS JOIN LATERAL (VALUES (
      a.addon_id IN ('pace-fast','pace-medium','pace-slow'),
      coalesce(to_char(e.last_month,'YYYY-MM')<bill_month,false)
    )) item(is_pace,ended)
    WHERE a.order_id=o.id AND a.kind='monthly'
  ) monthly
  WHERE o.id=paying_order
$$;

REVOKE ALL ON FUNCTION public.portal_pace_pricing(text,text,timestamptz) FROM PUBLIC;

-- The Pace a customer chose at checkout. It is no part of the order's price and
-- becomes an agreement once the project is complete.
CREATE TABLE public.portal_order_pace_choices (
  order_id text PRIMARY KEY REFERENCES public.portal_orders(id) ON DELETE CASCADE,
  addon_id text NOT NULL CHECK (addon_id IN ('pace-slow','pace-medium','pace-fast')),
  addon_minor bigint NOT NULL CHECK (addon_minor > 0 AND addon_minor % 100 = 0),
  early_start_at timestamptz NOT NULL,
  lang text NOT NULL CHECK (lang IN ('en','da')),
  portal text NOT NULL CHECK (char_length(portal) BETWEEN 1 AND 2048),
  terms_sha256 public.portal_consent_hash NOT NULL
);
REVOKE ALL ON public.portal_order_pace_choices FROM PUBLIC;

ALTER TABLE public.portal_pace_changes
  ADD COLUMN notice_required boolean NOT NULL DEFAULT false,
  ADD CONSTRAINT paid_pace_notice CHECK (NOT notice_required OR addon_id <> 'pace-none'),
  ADD CONSTRAINT new_paid_pace_needs_notice CHECK (notice_required OR addon_id = 'pace-none') NOT VALID;

ALTER TABLE public.portal_pace_changes RENAME TO portal_pace_agreements;

CREATE TABLE public.portal_pace_notice_receipts (
  change_id text PRIMARY KEY REFERENCES public.portal_pace_agreements(id) ON DELETE CASCADE,
  acknowledged_at timestamptz NOT NULL,
  withdrawal_ends_at timestamptz NOT NULL CHECK (withdrawal_ends_at > acknowledged_at),
  effective_month date NOT NULL CHECK (extract(day FROM effective_month) = 1)
);

-- Legacy invoice workers commit the first recorded amount for each month.
-- Give them the agreed renewal month once the notice window has closed.
-- Only receipt-aware card workers may schedule new provider changes.
CREATE VIEW public.portal_pace_changes WITH (security_invoker = true) AS
  SELECT p.id,p.order_id,p.addon_id,p.addon_minor,p.monthly_minor,
         coalesce(n.effective_month,p.effective_month) AS effective_month,p.accepted_at,
         p.issuer,p.subject,p.lang,p.review_sha256,p.terms_sha256,p.recipient,p.mail_subject,p.mail_body
  FROM public.portal_pace_agreements p
  LEFT JOIN public.portal_pace_notice_receipts n ON p.notice_required AND n.change_id=p.id
  WHERE NOT p.notice_required OR (
    n.withdrawal_ends_at<=statement_timestamp()
    AND EXISTS (SELECT 1 FROM public.portal_orders o WHERE o.id=p.order_id AND o.collection='invoice')
  );

-- Older pods can still write endings. The table check requires a notice for
-- paid changes, and this trigger uses the inserting role's own permissions.
CREATE FUNCTION public.portal_insert_legacy_pace_change()
RETURNS trigger LANGUAGE plpgsql SECURITY INVOKER SET search_path=pg_catalog,pg_temp AS $$
BEGIN
  INSERT INTO public.portal_pace_agreements
    (id,order_id,addon_id,addon_minor,monthly_minor,effective_month,accepted_at,
     issuer,subject,lang,review_sha256,terms_sha256,recipient,mail_subject,mail_body)
  VALUES (NEW.id,NEW.order_id,NEW.addon_id,NEW.addon_minor,NEW.monthly_minor,NEW.effective_month,NEW.accepted_at,
          NEW.issuer,NEW.subject,NEW.lang,NEW.review_sha256,NEW.terms_sha256,NEW.recipient,NEW.mail_subject,NEW.mail_body);
  RETURN NEW;
END;
$$;
REVOKE ALL ON FUNCTION public.portal_insert_legacy_pace_change() FROM PUBLIC;

CREATE TRIGGER portal_insert_legacy_pace_change
  INSTEAD OF INSERT ON public.portal_pace_changes
  FOR EACH ROW EXECUTE FUNCTION public.portal_insert_legacy_pace_change();

CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed
    AFTER INSERT OR UPDATE OR DELETE ON public.portal_pace_notice_receipts
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION public.portal_record_work_queue_revision();

-- Legacy amendments keep their stored month. A new purchase affects this
-- month only when the buyer's acknowledgement was recorded by the observation.
CREATE OR REPLACE FUNCTION public.portal_pace_pricing(paying_order text, bill_month text, observed_at timestamptz)
RETURNS TABLE (addon_id text, gross_minor bigint)
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
  WITH amendment AS (
    SELECT p.addon_id,p.addon_minor
    FROM public.portal_pace_agreements p
    LEFT JOIN public.portal_pace_notice_receipts n ON n.change_id=p.id
    LEFT JOIN public.portal_pace_withdrawals w ON w.change_id=p.id AND w.withdrawn_at<=observed_at
    WHERE p.order_id=paying_order AND p.accepted_at<=observed_at AND w.change_id IS NULL
      AND (NOT p.notice_required OR
        (n.acknowledged_at<=observed_at AND n.withdrawal_ends_at<=observed_at))
      AND to_char(coalesce(n.effective_month,p.effective_month),'YYYY-MM')<=bill_month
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

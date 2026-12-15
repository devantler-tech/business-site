ALTER TABLE public.portal_pace_changes
  ADD COLUMN notice_required boolean NOT NULL DEFAULT false,
  ADD CONSTRAINT paid_pace_notice CHECK (NOT notice_required OR addon_id <> 'pace-none');

CREATE TABLE public.portal_pace_notice_receipts (
  change_id text PRIMARY KEY REFERENCES public.portal_pace_changes(id) ON DELETE CASCADE,
  acknowledged_at timestamptz NOT NULL,
  withdrawal_ends_at timestamptz NOT NULL CHECK (withdrawal_ends_at > acknowledged_at),
  effective_month date NOT NULL CHECK (extract(day FROM effective_month) = 1)
);

CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed
    AFTER INSERT OR UPDATE OR DELETE ON public.portal_pace_notice_receipts
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION public.portal_record_work_queue_revision();

-- Legacy amendments keep their stored month. A new purchase affects this
-- month only when the buyer's acknowledgement was recorded by the observation.
CREATE OR REPLACE FUNCTION public.portal_pace_pricing(paying_order text, bill_month text, observed_at timestamptz)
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
    LEFT JOIN public.portal_pace_notice_receipts n ON n.change_id=p.id
    WHERE p.order_id=paying_order AND p.accepted_at<=observed_at
      AND (NOT p.notice_required OR
        (n.acknowledged_at<=observed_at AND n.withdrawal_ends_at<=observed_at))
      AND to_char(coalesce(n.effective_month,p.effective_month),'YYYY-MM')<=bill_month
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

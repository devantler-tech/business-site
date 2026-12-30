-- Keep the operator's notice and the customer's shorter one side by side.
-- The original month and source must match the order's actual notice.
ALTER TABLE public.portal_order_ends
  ADD CONSTRAINT portal_order_end_original UNIQUE (order_id,source,last_month);

CREATE TABLE public.portal_earlier_order_ends (
  order_id text PRIMARY KEY,
  original_source text NOT NULL DEFAULT 'operator' CHECK (original_source='operator'),
  original_last_month date NOT NULL,
  last_month date NOT NULL CHECK (isfinite(last_month) AND extract(day FROM last_month)=1 AND last_month<original_last_month),
  client_issuer text NOT NULL CHECK (client_issuer<>''),
  client_subject text NOT NULL CHECK (client_subject<>''),
  client_confirmation text NOT NULL CHECK (octet_length(client_confirmation) BETWEEN 1 AND 4096),
  recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  FOREIGN KEY (order_id,original_source,original_last_month)
    REFERENCES public.portal_order_ends(order_id,source,last_month)
);

-- A receipt for the original date cannot confirm the customer's earlier one.
CREATE TABLE public.portal_earlier_card_cancellations (
  subscription_id text PRIMARY KEY,
  order_id text NOT NULL REFERENCES public.portal_earlier_order_ends(order_id),
  cancel_at timestamptz NOT NULL CHECK (isfinite(cancel_at)),
  recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  FOREIGN KEY (subscription_id,order_id) REFERENCES public.portal_card_checkouts(subscription_id,order_id)
);

CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed
  AFTER INSERT OR UPDATE OR DELETE ON public.portal_earlier_order_ends
  DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION public.portal_record_work_queue_revision();

CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed
  AFTER INSERT OR UPDATE OR DELETE ON public.portal_earlier_card_cancellations
  DEFERRABLE INITIALLY DEFERRED
  FOR EACH ROW EXECUTE FUNCTION public.portal_record_work_queue_revision();

-- The outbox admits one message for each order and kind.
ALTER TABLE public.portal_mail_outbox
  DROP CONSTRAINT portal_mail_outbox_kind_check,
  ADD CONSTRAINT portal_mail_outbox_kind_check CHECK (
    kind IN ('order-confirmation','withdrawal-receipt','billing-end','earlier-billing-end','card-stopped')
    OR kind ~ '^addon-end:[a-z][a-z-]{1,30}$');

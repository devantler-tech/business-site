-- The customer gets one email when an order's monthly billing ends, one for each
-- add-on that ends on its own, and one when Stripe stops the card payment (#1722).
ALTER TABLE public.portal_mail_outbox
  DROP CONSTRAINT portal_mail_outbox_kind_check,
  ADD CONSTRAINT portal_mail_outbox_kind_check CHECK(
    kind IN ('order-confirmation','withdrawal-receipt','billing-end','card-stopped') OR kind ~ '^addon-end:[a-z][a-z-]{1,30}$');

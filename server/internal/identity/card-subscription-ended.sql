-- When Stripe really ended a card subscription (#1812). The planned end stays in
-- portal_card_cancellations, because it also decides which months fund work.
ALTER TABLE public.portal_card_checkouts ADD COLUMN subscription_ended_at timestamptz
  CONSTRAINT portal_card_checkouts_ended CHECK (subscription_ended_at IS NULL OR subscription_id IS NOT NULL);

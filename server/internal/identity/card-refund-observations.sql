-- Once a card refund fails, use the Stripe refund objects for that payment.
-- Observe the amount still returning to the customer in webhook lock order.
CREATE TABLE portal_card_refund_observations (
  seq bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  event_id text NOT NULL UNIQUE REFERENCES portal_stripe_events(id),
  order_id text NOT NULL REFERENCES portal_orders(id) ON DELETE CASCADE,
  reference text NOT NULL CHECK(reference ~ '^(cs|in)_[A-Za-z0-9_]{1,250}$'),
  charge text NOT NULL CHECK(charge ~ '^ch_[A-Za-z0-9_]{1,250}$'),
  amount_minor bigint NOT NULL CHECK(amount_minor >= 0),
  failure_reason text NOT NULL CHECK(failure_reason ~ '^[a-z_]{1,48}$')
);
CREATE INDEX portal_card_refund_observations_payment ON portal_card_refund_observations(reference,seq DESC);
CREATE INDEX portal_card_refund_observations_order ON portal_card_refund_observations(order_id);

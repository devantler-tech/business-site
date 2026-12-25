-- Card money the order's charges do not show. An 'unfunded' row is a payment that
-- pays for nothing: a wrong amount or currency, or a renewal after the order's end or
-- withdrawal; period names what is therefore still unpaid, if anything. A 'returned'
-- row is the total Stripe has refunded of one payment so far. A 'disputed' row is a
-- dispute, whose money may still come back, and a 'lost' row one that took it for good.
-- The operator's page reads them; nothing here funds or refunds anything.
CREATE TABLE portal_card_money (
  order_id text NOT NULL REFERENCES portal_orders(id),
  reference text NOT NULL CHECK(reference ~ '^(cs|in)_[A-Za-z0-9_]{1,250}$'),
  kind text NOT NULL CHECK(kind IN ('unfunded','returned','disputed','lost')),
  amount_minor bigint NOT NULL CHECK(amount_minor > 0),
  currency text NOT NULL DEFAULT '' CHECK(currency ~ '^([a-z]{3})?$'),
  period text NOT NULL DEFAULT '' CHECK(period ~ '^(acceptance|[0-9]{4}-[0-9]{2})?$'),
  dispute text NOT NULL DEFAULT '' CHECK(length(dispute) <= 255 AND (dispute <> '') = (kind IN ('disputed','lost'))),
  recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY(reference, kind, amount_minor, dispute)
);
CREATE UNIQUE INDEX portal_card_money_dispute ON portal_card_money(dispute, kind) WHERE dispute <> '';
CREATE INDEX portal_card_money_order ON portal_card_money(order_id);

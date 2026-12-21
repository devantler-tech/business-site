-- The card checkout, accepted agreement and provider intent must bind one order.
ALTER TABLE public.portal_card_checkouts ADD CONSTRAINT portal_card_checkouts_pace_order
    UNIQUE (subscription_id,order_id);
ALTER TABLE public.portal_pace_changes ADD CONSTRAINT portal_pace_changes_card_order
    UNIQUE (id,order_id);

CREATE TABLE public.portal_card_pace_intents (
    change_id text PRIMARY KEY,
    order_id text NOT NULL,
    subscription_id text NOT NULL,
    price_id text NOT NULL CHECK (price_id='' OR price_id ~ '^price_[A-Za-z0-9_]{1,250}$'),
    ready_at timestamptz NOT NULL CHECK (isfinite(ready_at)),
    FOREIGN KEY (change_id,order_id) REFERENCES public.portal_pace_changes(id,order_id) ON DELETE CASCADE,
    FOREIGN KEY (subscription_id,order_id) REFERENCES public.portal_card_checkouts(subscription_id,order_id) ON DELETE CASCADE
);

CREATE TABLE public.portal_card_pace_applications (
    change_id text PRIMARY KEY REFERENCES public.portal_card_pace_intents(change_id) ON DELETE CASCADE,
    applied_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

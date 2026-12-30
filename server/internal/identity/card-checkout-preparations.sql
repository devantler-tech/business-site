CREATE TABLE public.portal_card_checkout_preparations (
  order_id text PRIMARY KEY REFERENCES public.portal_orders(id) ON DELETE CASCADE,
  token text NOT NULL,
  reserved_until timestamptz NOT NULL
);

REVOKE ALL ON public.portal_card_checkout_preparations FROM PUBLIC;

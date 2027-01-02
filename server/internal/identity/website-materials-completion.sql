CREATE TABLE public.portal_website_materials_completions (
  order_id text PRIMARY KEY REFERENCES public.portal_orders(id) ON DELETE CASCADE,
  completed_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
REVOKE ALL ON public.portal_website_materials_completions FROM PUBLIC;


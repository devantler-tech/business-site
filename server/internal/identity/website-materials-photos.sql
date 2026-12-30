CREATE TABLE public.portal_website_photos (
  id text PRIMARY KEY CHECK (id ~ '^[A-Z2-7]{26}$'),
  order_id text NOT NULL REFERENCES public.portal_website_materials(order_id) ON DELETE CASCADE,
  photo bytea NOT NULL CHECK (octet_length(photo) BETWEEN 1 AND 1048576),
  description text NOT NULL CHECK (char_length(description) BETWEEN 1 AND 150),
  added_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX portal_website_photos_order ON public.portal_website_photos(order_id,added_at,id);
REVOKE ALL ON public.portal_website_photos FROM PUBLIC;

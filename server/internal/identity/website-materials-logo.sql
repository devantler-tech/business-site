ALTER TABLE public.portal_website_materials
  ADD COLUMN logo bytea CHECK (octet_length(logo) BETWEEN 1 AND 524288);

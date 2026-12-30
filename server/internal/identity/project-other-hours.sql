-- Keep the days with other hours beside the usual week. NULL means the customer has never
-- used them, so the website keeps the days it has itself.
ALTER TABLE public.portal_news_sites
  ADD COLUMN other_days jsonb CHECK (jsonb_typeof(other_days)='array' AND octet_length(other_days::text)<=40000),
  ADD CHECK (other_days IS NULL OR weekly_hours IS NOT NULL);

-- Keep one weekly schedule with the website's existing request and customer.
-- Existing sites have no hours until a customer saves them.
ALTER TABLE public.portal_news_sites
  ADD COLUMN weekly_hours jsonb CHECK (jsonb_typeof(weekly_hours)='array' AND octet_length(weekly_hours::text)<=1000),
  ADD COLUMN hours_revision text CHECK (hours_revision ~ '^[A-Z2-7]{26}$'),
  ADD CHECK ((weekly_hours IS NULL)=(hours_revision IS NULL));

-- One picture for a post (#2002). The name changes with the picture, so a website can see
-- that it already has it. The picture goes with its post.
ALTER TABLE public.portal_news_posts
  ADD COLUMN picture bytea CHECK (octet_length(picture) BETWEEN 1 AND 200000),
  ADD COLUMN picture_name text CHECK (picture_name ~ '^[0-9a-f]{12}$'),
  ADD CHECK ((picture IS NULL)=(picture_name IS NULL));

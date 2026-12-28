-- A customer writes the news of their own website (#1987). The website fetches the posts
-- from an address of its own, so the portal never writes to the website's repository.
-- The operator opens the news of a project and says which languages its website has.
CREATE TABLE public.portal_news_sites (
  request_id text PRIMARY KEY,
  client_id text NOT NULL,
  address text NOT NULL UNIQUE CHECK (address ~ '^[A-Z2-7]{26}$'),
  languages text NOT NULL CHECK (languages IN ('da','en','da,en')),
  opened_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  FOREIGN KEY (request_id,client_id) REFERENCES public.portal_requests(id,client_id) ON DELETE CASCADE
);
REVOKE ALL ON public.portal_news_sites FROM PUBLIC;

-- One row per post, as it is now. A correction replaces it, and a removed post is gone.
-- The post is the last part of its address on the website, so a correction keeps it.
CREATE TABLE public.portal_news_posts (
  request_id text NOT NULL,
  client_id text NOT NULL,
  post text NOT NULL CHECK (post ~ '^[a-z0-9]+(-[a-z0-9]+)*$' AND char_length(post)<=70),
  submission_key text NOT NULL CHECK (submission_key ~ '^[A-Z2-7]{26}$'),
  version text NOT NULL CHECK (version ~ '^[A-Z2-7]{26}$'),
  day date NOT NULL,
  texts jsonb NOT NULL CHECK (jsonb_typeof(texts)='object' AND octet_length(texts::text)<=120000),
  saved_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY (request_id,post),
  UNIQUE (request_id,submission_key),
  FOREIGN KEY (request_id,client_id) REFERENCES public.portal_requests(id,client_id) ON DELETE CASCADE
);
REVOKE ALL ON public.portal_news_posts FROM PUBLIC;

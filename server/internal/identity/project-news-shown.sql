-- The page tells the customer which posts are on the website (#2003). The website says how
-- new the newest post it shows is, and shown_at keeps that. website is where a visitor reads
-- the posts. Without it the portal follows nothing.
ALTER TABLE public.portal_news_sites
  ADD COLUMN website text CHECK (website ~ '^https://[a-z0-9.-]{1,200}$'),
  ADD COLUMN shown_at timestamptz;

-- The operator gets one email when a post has waited too long.
ALTER TABLE public.portal_operator_mails
  DROP CONSTRAINT portal_operator_mails_kind_check,
  ADD CONSTRAINT portal_operator_mails_kind_check CHECK (
    (kind IN ('request','accepted','declined','order','withdrawal','feedback','answer','cancelled','request-waiting','offer-waiting','news-late') AND num_nonnulls(report_id,workspace_id,last_month)=0 AND request_id IS NOT NULL) OR
    ((kind IN ('hosting-ended','pace-ended','pace-withdrawn') OR kind ~ '^addon-ended:[a-z][a-z-]{1,30}$') AND request_id IS NOT NULL AND num_nonnulls(report_id,workspace_id)=0) OR
    (kind IN ('problem','hosting') AND report_id IS NOT NULL AND num_nonnulls(request_id,workspace_id,last_month)=0 AND version=0) OR
    (kind='new-customer' AND num_nonnulls(request_id,workspace_id)=1 AND num_nonnulls(report_id,last_month)=0 AND version=0) OR
    (kind='sign-in-due' AND num_nonnulls(request_id,report_id,workspace_id,last_month)=0 AND version=0));

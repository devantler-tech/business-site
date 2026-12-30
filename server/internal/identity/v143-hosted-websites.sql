-- v143 (#2081). Keep only the latest check for the address the operator saved.
-- Changing the address gives it a new revision, so a late reply cannot describe
-- its replacement. The incident number continues across revisions.
CREATE TABLE public.portal_hosted_websites (
  request_id text PRIMARY KEY,
  client_id text NOT NULL,
  address text NOT NULL CHECK (address ~ '^https://[^/[:space:]]' AND octet_length(address)<=2048),
  revision uuid NOT NULL DEFAULT gen_random_uuid(),
  checked_at timestamptz,
  result text NOT NULL DEFAULT 'unchecked' CHECK (result IN ('unchecked','answered','failed')),
  failed_since timestamptz,
  down boolean NOT NULL DEFAULT false,
  incident integer NOT NULL DEFAULT 0 CHECK (incident>=0),
  CHECK (checked_at IS NOT NULL OR (result='unchecked' AND NOT down)),
  CHECK ((failed_since IS NOT NULL)=(result='failed' OR down)),
  CHECK (NOT down OR (incident>0 AND result<>'answered')),
  FOREIGN KEY (request_id,client_id) REFERENCES public.portal_requests(id,client_id) ON DELETE CASCADE
);
REVOKE ALL ON public.portal_hosted_websites FROM PUBLIC;

-- The existing unique key (kind,request_id,version) admits one alert and one
-- recovery per incident. The messages carry no address or website content.
ALTER TABLE public.portal_operator_mails
  DROP CONSTRAINT portal_operator_mails_kind_check,
  ADD CONSTRAINT portal_operator_mails_kind_check CHECK (
    (request_id IS NOT NULL AND num_nonnulls(report_id,workspace_id)=0 AND (
      (kind IN ('website-down','website-up') AND version>0 AND last_month IS NULL) OR
      (kind IN ('request','accepted','declined','order','withdrawal','feedback','answer',
                'cancelled','request-waiting','offer-waiting','news-late','delivery-near','delivery-late') AND last_month IS NULL) OR
      kind IN ('hosting-ended','pace-ended','pace-withdrawn') OR kind ~ '^addon-ended:[a-z][a-z-]{1,30}$')) OR
    (kind IN ('problem','hosting') AND report_id IS NOT NULL AND num_nonnulls(request_id,workspace_id,last_month)=0 AND version=0) OR
    (kind='new-customer' AND num_nonnulls(request_id,workspace_id)=1 AND num_nonnulls(report_id,last_month)=0 AND version=0) OR
    (kind='sign-in-due' AND num_nonnulls(request_id,report_id,workspace_id,last_month)=0 AND version=0));

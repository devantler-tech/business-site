-- The operator also gets one email when an offer has had no answer for a week, and one
-- when a request has waited two working days for its offer (#1922).
ALTER TABLE public.portal_operator_mails
  DROP CONSTRAINT portal_operator_mails_kind_check,
  ADD CONSTRAINT portal_operator_mails_kind_check CHECK (
    (kind IN ('request','accepted','declined','order','withdrawal','feedback','cancelled','request-waiting','offer-waiting') AND num_nonnulls(report_id,workspace_id,last_month)=0 AND request_id IS NOT NULL) OR
    ((kind IN ('hosting-ended','pace-ended','pace-withdrawn') OR kind ~ '^addon-ended:[a-z][a-z-]{1,30}$') AND request_id IS NOT NULL AND num_nonnulls(report_id,workspace_id)=0) OR
    (kind IN ('problem','hosting') AND report_id IS NOT NULL AND num_nonnulls(request_id,workspace_id,last_month)=0 AND version=0) OR
    (kind='new-customer' AND num_nonnulls(request_id,workspace_id)=1 AND num_nonnulls(report_id,last_month)=0 AND version=0));

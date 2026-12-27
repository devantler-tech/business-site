-- The operator also gets one email when a customer ends hosting, an add-on or Pace,
-- withdraws from a Pace agreement or cancels a request (#1906). The kind names the
-- add-on, and last_month is the last month that is paid for, when there is one.
ALTER TABLE public.portal_operator_mails
  ADD COLUMN last_month date CHECK (extract(day FROM last_month) = 1),
  DROP CONSTRAINT portal_operator_mails_kind_check,
  ADD CONSTRAINT portal_operator_mails_kind_check CHECK (
    (kind IN ('request','accepted','declined','order','withdrawal','feedback','cancelled') AND num_nonnulls(report_id,workspace_id,last_month)=0 AND request_id IS NOT NULL) OR
    ((kind IN ('hosting-ended','pace-ended','pace-withdrawn') OR kind ~ '^addon-ended:[a-z][a-z-]{1,30}$') AND request_id IS NOT NULL AND num_nonnulls(report_id,workspace_id)=0) OR
    (kind IN ('problem','hosting') AND report_id IS NOT NULL AND num_nonnulls(request_id,workspace_id,last_month)=0 AND version=0) OR
    (kind='new-customer' AND num_nonnulls(request_id,workspace_id)=1 AND num_nonnulls(report_id,last_month)=0 AND version=0));

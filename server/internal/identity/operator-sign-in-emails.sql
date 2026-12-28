-- The operator also gets one email when a closed sign-in is due for deletion (#1950).
-- A row names the sign-in and its last day, so somebody who comes back and leaves again
-- is announced again. The nightly retention job removes it with the portal's own history
-- of that person.
ALTER TABLE public.portal_operator_mails
  ADD COLUMN subject text,
  ADD COLUMN due_on date,
  DROP CONSTRAINT portal_operator_mails_kind_check,
  ADD CONSTRAINT portal_operator_mails_sign_in UNIQUE (subject,due_on),
  ADD CONSTRAINT portal_operator_mails_sign_in_check CHECK (num_nonnulls(subject,due_on)=CASE WHEN kind='sign-in-due' THEN 2 ELSE 0 END),
  ADD CONSTRAINT portal_operator_mails_kind_check CHECK (
    (kind IN ('request','accepted','declined','order','withdrawal','feedback','answer','cancelled','request-waiting','offer-waiting') AND num_nonnulls(report_id,workspace_id,last_month)=0 AND request_id IS NOT NULL) OR
    ((kind IN ('hosting-ended','pace-ended','pace-withdrawn') OR kind ~ '^addon-ended:[a-z][a-z-]{1,30}$') AND request_id IS NOT NULL AND num_nonnulls(report_id,workspace_id)=0) OR
    (kind IN ('problem','hosting') AND report_id IS NOT NULL AND num_nonnulls(request_id,workspace_id,last_month)=0 AND version=0) OR
    (kind='new-customer' AND num_nonnulls(request_id,workspace_id)=1 AND num_nonnulls(report_id,last_month)=0 AND version=0) OR
    (kind='sign-in-due' AND num_nonnulls(request_id,report_id,workspace_id,last_month)=0 AND version=0));

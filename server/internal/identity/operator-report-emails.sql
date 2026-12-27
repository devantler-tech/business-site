-- The operator also gets an email about new reports of problems and of illegal
-- content (#1836). A report belongs to no request, so a row names one or the other,
-- and goes with it. Reports that arrive close together share one email: their rows
-- are added together, and no more are added for an hour after the latest attempt.
ALTER TABLE public.portal_operator_mails
  DROP CONSTRAINT portal_operator_mails_kind_check,
  DROP CONSTRAINT portal_operator_mails_pkey,
  ALTER COLUMN request_id DROP NOT NULL,
  ADD COLUMN report_id text UNIQUE REFERENCES public.portal_issue_reports(id) ON DELETE CASCADE,
  ADD CONSTRAINT portal_operator_mails_event UNIQUE (kind,request_id,version),
  ADD CONSTRAINT portal_operator_mails_kind_check CHECK (
    (kind IN ('request','accepted','declined','order','withdrawal') AND request_id IS NOT NULL AND report_id IS NULL) OR
    (kind IN ('problem','hosting') AND request_id IS NULL AND report_id IS NOT NULL AND version=0));

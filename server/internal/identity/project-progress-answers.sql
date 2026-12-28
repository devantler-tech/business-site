-- What the customer answers when a project waits for them (#1920). A status takes one
-- answer, and the answer keeps the version of the text that the customer saw. Version 0 is
-- a status without a text. The operator gets one email about each answer.
CREATE TABLE public.portal_project_progress_answers (
  request_id text NOT NULL,
  client_id text NOT NULL,
  revision bigint NOT NULL,
  note_version bigint NOT NULL CHECK (note_version>=0),
  outcome text NOT NULL CHECK (outcome IN ('answer','looks-right','change')),
  details text NOT NULL CHECK (char_length(details)<=1000 AND (outcome='looks-right' OR btrim(details)<>'')),
  received_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY (request_id,client_id,revision),
  FOREIGN KEY (request_id,client_id,revision) REFERENCES public.portal_project_progress(request_id,client_id,revision) ON DELETE CASCADE
);
REVOKE ALL ON public.portal_project_progress_answers FROM PUBLIC;

ALTER TABLE public.portal_operator_mails
  DROP CONSTRAINT portal_operator_mails_kind_check,
  ADD CONSTRAINT portal_operator_mails_kind_check CHECK (
    (kind IN ('request','accepted','declined','order','withdrawal','feedback','cancelled','request-waiting','offer-waiting','answer') AND num_nonnulls(report_id,workspace_id,last_month)=0 AND request_id IS NOT NULL) OR
    ((kind IN ('hosting-ended','pace-ended','pace-withdrawn') OR kind ~ '^addon-ended:[a-z][a-z-]{1,30}$') AND request_id IS NOT NULL AND num_nonnulls(report_id,workspace_id)=0) OR
    (kind IN ('problem','hosting') AND report_id IS NOT NULL AND num_nonnulls(request_id,workspace_id,last_month)=0 AND version=0) OR
    (kind='new-customer' AND num_nonnulls(request_id,workspace_id)=1 AND num_nonnulls(report_id,last_month)=0 AND version=0));

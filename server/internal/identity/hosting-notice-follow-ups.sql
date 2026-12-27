-- What the operator records on a decision about illegal content (#1879): that the reporter or
-- the customer was told in another way after the email failed, or that somebody complained.
CREATE TABLE public.portal_hosting_notice_follow_ups (
  report_id text NOT NULL,
  revision integer NOT NULL,
  kind text NOT NULL CHECK(kind IN ('reporter-told','customer-told','complaint')),
  happened_on date NOT NULL,
  note text NOT NULL CHECK(char_length(note) <= 500),
  recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY(report_id,revision,kind),
  FOREIGN KEY(report_id,revision) REFERENCES public.portal_hosting_notice_decisions(report_id,revision) ON DELETE CASCADE,
  CHECK(kind='complaint' OR note<>'')
);
REVOKE ALL ON public.portal_hosting_notice_follow_ups FROM PUBLIC;

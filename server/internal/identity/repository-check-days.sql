-- v180 (#2408). GitHub reconciliation runs once per App and UTC day.
CREATE TABLE public.portal_repository_check_days (
  app_id bigint NOT NULL CHECK (app_id>0),
  check_day date NOT NULL DEFAULT ((statement_timestamp() AT TIME ZONE 'UTC')::date),
  PRIMARY KEY (app_id, check_day)
);
REVOKE ALL ON public.portal_repository_check_days FROM PUBLIC;

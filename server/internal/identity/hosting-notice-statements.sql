-- cspell:words cntrl
CREATE TABLE public.portal_hosting_notice_statements (
  report_id text NOT NULL,
  revision integer NOT NULL,
  workspace_id text NOT NULL CHECK(char_length(workspace_id) BETWEEN 1 AND 100),
  contact_revision bigint NOT NULL CHECK(contact_revision>0),
  recipient_sha256 bytea NOT NULL CHECK(octet_length(recipient_sha256)=32),
  locale text NOT NULL CHECK(locale IN ('en','da')),
  subject text NOT NULL CHECK(char_length(subject) BETWEEN 1 AND 200 AND subject !~ '[[:cntrl:]]'),
  body text NOT NULL CHECK(char_length(body) BETWEEN 1 AND 6000),
  attempt_count integer NOT NULL DEFAULT 0 CHECK(attempt_count BETWEEN 0 AND 3),
  state text NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','unconfirmed','sent','blocked')),
  state_changed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY(report_id,revision),
  FOREIGN KEY(report_id,revision) REFERENCES public.portal_hosting_notice_decisions(report_id,revision) ON DELETE CASCADE,
  CHECK(state IN ('pending','blocked') OR attempt_count>0)
);

CREATE INDEX portal_hosting_statement_dispatch
  ON public.portal_hosting_notice_statements((attempt_count>0),state_changed_at,report_id,revision)
  WHERE state='pending' AND attempt_count<3;

REVOKE ALL ON public.portal_hosting_notice_statements FROM PUBLIC;

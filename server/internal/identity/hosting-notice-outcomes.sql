CREATE TABLE portal_hosting_notice_outcomes (
  report_id text NOT NULL,
  revision integer NOT NULL,
  queued_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  attempt_count integer NOT NULL DEFAULT 0 CHECK(attempt_count BETWEEN 0 AND 3),
  last_attempt_at timestamptz,
  submission_unconfirmed boolean NOT NULL DEFAULT false,
  sent_at timestamptz,
  PRIMARY KEY(report_id,revision),
  FOREIGN KEY(report_id,revision) REFERENCES portal_hosting_notice_decisions(report_id,revision) ON DELETE CASCADE,
  CHECK((attempt_count=0)=(last_attempt_at IS NULL)),
  CHECK(NOT submission_unconfirmed OR (attempt_count>0 AND sent_at IS NULL)),
  CHECK(sent_at IS NULL OR (last_attempt_at IS NOT NULL AND sent_at>=last_attempt_at))
);

CREATE INDEX portal_hosting_outcome_dispatch
  ON portal_hosting_notice_outcomes(last_attempt_at NULLS FIRST,queued_at,report_id,revision)
  WHERE sent_at IS NULL AND NOT submission_unconfirmed AND attempt_count<3;

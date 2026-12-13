CREATE TABLE portal_hosting_notice_outcomes (
  report_id text NOT NULL,
  revision integer NOT NULL,
  attempt_count integer NOT NULL DEFAULT 0 CHECK(attempt_count BETWEEN 0 AND 3),
  state text NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','unconfirmed','sent')),
  state_changed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY(report_id,revision),
  FOREIGN KEY(report_id,revision) REFERENCES portal_hosting_notice_decisions(report_id,revision) ON DELETE CASCADE,
  CHECK(state='pending' OR attempt_count>0)
);

CREATE INDEX portal_hosting_outcome_dispatch
  ON portal_hosting_notice_outcomes((attempt_count>0),state_changed_at,report_id,revision)
  WHERE state='pending' AND attempt_count<3;

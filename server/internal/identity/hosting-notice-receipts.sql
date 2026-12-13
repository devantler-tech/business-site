CREATE TABLE portal_hosting_notice_receipts (
  report_id text PRIMARY KEY REFERENCES portal_issue_reports(id) ON DELETE CASCADE,
  attempt_count integer NOT NULL DEFAULT 0 CHECK(attempt_count BETWEEN 0 AND 3),
  last_attempt_at timestamptz,
  submission_unconfirmed boolean NOT NULL DEFAULT false,
  sent_at timestamptz,
  CHECK((attempt_count=0)=(last_attempt_at IS NULL)),
  CHECK(NOT submission_unconfirmed OR (attempt_count>0 AND sent_at IS NULL)),
  CHECK(sent_at IS NULL OR (last_attempt_at IS NOT NULL AND sent_at>=last_attempt_at))
);

CREATE INDEX portal_hosting_receipt_mail_time ON portal_hosting_notice_receipts((coalesce(sent_at,last_attempt_at)))
  WHERE sent_at IS NOT NULL OR submission_unconfirmed;

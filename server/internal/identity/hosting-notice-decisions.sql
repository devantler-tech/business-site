CREATE TABLE portal_hosting_notice_decisions (
  report_id text NOT NULL REFERENCES portal_issue_reports(id) ON DELETE CASCADE,
  revision integer NOT NULL CHECK(revision > 0),
  outcome text NOT NULL CHECK(outcome IN ('no-restriction','restriction')),
  facts text NOT NULL CHECK(char_length(facts) BETWEEN 1 AND 2000),
  basis text NOT NULL CHECK(char_length(basis) <= 600),
  measure text NOT NULL CHECK(char_length(measure) <= 900),
  redress text NOT NULL CHECK(char_length(redress) BETWEEN 1 AND 1000),
  recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY(report_id,revision),
  CHECK(outcome <> 'restriction' OR (basis <> '' AND measure <> ''))
);

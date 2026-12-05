CREATE TABLE portal_issue_reports (
  id text PRIMARY KEY CHECK(id ~ '^[A-Z2-7]{26}$'),
  received_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  locale text NOT NULL CHECK(locale IN ('en','da')),
  kind text NOT NULL CHECK(kind IN ('problem','hosting')),
  category text NOT NULL,
  location text NOT NULL CHECK(length(location) <= 2048),
  reason text NOT NULL CHECK(length(reason) BETWEEN 1 AND 2000),
  reporter_name text NOT NULL CHECK(length(reporter_name) <= 120),
  reporter_email text NOT NULL CHECK(length(reporter_email) <= 254),
  input_hash bytea NOT NULL CHECK(octet_length(input_hash)=32),
  CHECK((kind='problem' AND category IN ('display','sign-in','other') AND length(location)<=160 AND reporter_name='') OR
        (kind='hosting' AND category IN ('other','child-safety') AND location<>'' AND
         (category='child-safety' OR (reporter_name<>'' AND reporter_email<>''))))
);

CREATE INDEX portal_issue_reports_received ON portal_issue_reports(kind,received_at DESC,id COLLATE "C" DESC);

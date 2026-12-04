CREATE TABLE portal_project_progress (
    request_id text NOT NULL,
    client_id text NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    submission_key portal_consent_key NOT NULL,
    stage text NOT NULL CHECK (stage IN ('in-progress', 'awaiting-input', 'ready-for-review')),
    operator_issuer text NOT NULL,
    operator_subject text NOT NULL,
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (request_id, client_id, revision),
    UNIQUE (request_id, client_id, submission_key),
    FOREIGN KEY (request_id, client_id) REFERENCES portal_requests(id, client_id) ON DELETE CASCADE
);
REVOKE ALL ON portal_project_progress FROM PUBLIC;

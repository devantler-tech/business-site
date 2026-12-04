CREATE TABLE portal_agent_offer_drafts (
  request_id text NOT NULL,
  client_id text NOT NULL,
  actor_issuer text NOT NULL,
  actor_subject text NOT NULL,
  submission_key text NOT NULL CHECK(submission_key ~ '^[A-Z2-7]{26}$'),
  request_revision integer NOT NULL CHECK(request_revision >= 0),
  payload jsonb NOT NULL CHECK(jsonb_typeof(payload)='object'),
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY(request_id,client_id,actor_issuer,actor_subject,submission_key),
  FOREIGN KEY(request_id,client_id) REFERENCES portal_requests(id,client_id) ON DELETE CASCADE
);

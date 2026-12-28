-- What the customer has to answer or look at, next to the status it belongs to (#1918).
-- A correction adds a version; the status, its time and its email stay as they are.
CREATE TABLE public.portal_project_progress_notes (
  request_id text NOT NULL,
  client_id text NOT NULL,
  revision bigint NOT NULL,
  version bigint NOT NULL CHECK (version>0),
  submission_key public.portal_consent_key NOT NULL,
  note text NOT NULL CHECK (char_length(note)<=1000),
  link text NOT NULL CHECK (link='' OR (starts_with(link,'https://') AND char_length(link)<=2000)),
  operator_issuer text NOT NULL,
  operator_subject text NOT NULL,
  recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY (request_id,client_id,revision,version),
  UNIQUE (request_id,client_id,submission_key),
  FOREIGN KEY (request_id,client_id,revision) REFERENCES public.portal_project_progress(request_id,client_id,revision) ON DELETE CASCADE,
  CHECK (note<>'' OR link<>'')
);
REVOKE ALL ON public.portal_project_progress_notes FROM PUBLIC;

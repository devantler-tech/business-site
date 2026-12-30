-- v146 (#2132). The revisions a customer is owed when paid work has stopped. A branch that
-- moves or disappears afterwards doesn't change them. Work is described by three lists of the
-- same length. A later stop, or other paid work, gets a row of its own.
CREATE TABLE public.portal_code_snapshots (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    request_id text NOT NULL,
    client_id text NOT NULL,
    repository text NOT NULL,
    collect_until timestamptz NOT NULL,
    paid text[] NOT NULL,
    pulls integer[] NOT NULL,
    revision text NOT NULL CHECK (revision ~ '^[0-9a-f]{40}$'),
    work_revisions text[] NOT NULL CHECK (
        array_position(work_revisions,NULL) IS NULL
        AND array_to_string(work_revisions,',') ~ '^([0-9a-f]{40}(,[0-9a-f]{40})*)?$'),
    work_purposes text[] NOT NULL CHECK (
        array_position(work_purposes,NULL) IS NULL
        AND work_purposes <@ ARRAY['','feature','fix','design','tests','docs']),
    work_reviewed boolean[] NOT NULL CHECK (array_position(work_reviewed,NULL) IS NULL),
    work_omitted boolean NOT NULL,
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK (cardinality(work_revisions)=cardinality(work_purposes) AND cardinality(work_revisions)=cardinality(work_reviewed)),
    UNIQUE (request_id,client_id,repository,collect_until,paid,pulls),
    FOREIGN KEY (request_id,client_id) REFERENCES public.portal_requests(id,client_id) ON DELETE CASCADE
);
REVOKE ALL ON public.portal_code_snapshots FROM PUBLIC;

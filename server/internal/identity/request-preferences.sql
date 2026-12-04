ALTER TABLE public.portal_requests
  ADD COLUMN request_hosting text NOT NULL DEFAULT ''
    CHECK (request_hosting IN ('', 'include', 'standalone')),
  ADD COLUMN request_pace text NOT NULL DEFAULT ''
    CHECK (request_pace = '' OR
      (request_hosting = 'include' AND request_pace IN ('pace-slow', 'pace-medium', 'pace-fast'))),
  ADD COLUMN request_addons text[] NOT NULL DEFAULT '{}',
  ADD CONSTRAINT portal_request_preferences_for_new_projects CHECK (
    (project_order_id IS NULL AND product <> 'other') OR
    (request_hosting = '' AND request_pace = '' AND cardinality(request_addons) = 0)
  );

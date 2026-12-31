-- v175 (#2360). One email when the operator declines a project that nobody ordered. Its
-- event is far below every revision of a domain, so it never meets one of them.
ALTER TABLE public.portal_progress_mails
  DROP CONSTRAINT portal_progress_mails_kind_check,
  ADD CONSTRAINT portal_progress_mails_kind_check CHECK (
    (event>0 AND kind IN ('awaiting-input','ready-for-review')) OR
    (event=0 AND kind IN ('complete','partial')) OR
    (event<0 AND kind='domain-works') OR
    (event=-9223372036854775807 AND kind='project-declined'));

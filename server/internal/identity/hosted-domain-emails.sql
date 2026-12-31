-- v163 (#2166). One email per saved domain, once both of its names work. The event is the
-- negative revision of the domain, so it never meets a status (from 1) or the delivery (0).
ALTER TABLE public.portal_hosted_domains ADD COLUMN revision bigint NOT NULL DEFAULT 1 CHECK (revision>0);
ALTER TABLE public.portal_progress_mails
  DROP CONSTRAINT portal_progress_mails_event_check,
  DROP CONSTRAINT portal_progress_mails_kind_check,
  DROP CONSTRAINT portal_progress_mails_check,
  ADD CONSTRAINT portal_progress_mails_kind_check CHECK (
    (event>0 AND kind IN ('awaiting-input','ready-for-review')) OR
    (event=0 AND kind IN ('complete','partial')) OR
    (event<0 AND kind='domain-works'));

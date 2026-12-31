-- v162 (#2166). Whether each name of the saved domain reaches us. Saving another
-- domain starts again from unchecked.
ALTER TABLE public.portal_hosted_domains
  ADD COLUMN checked_at timestamptz,
  ADD COLUMN state text NOT NULL DEFAULT 'unchecked' CHECK (state IN ('unchecked','elsewhere','waiting','works')),
  ADD COLUMN www_state text NOT NULL DEFAULT 'unchecked' CHECK (www_state IN ('unchecked','elsewhere','waiting','works')),
  ADD CONSTRAINT portal_hosted_domains_checked CHECK (checked_at IS NOT NULL OR (state='unchecked' AND www_state='unchecked'));

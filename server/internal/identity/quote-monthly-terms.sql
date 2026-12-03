ALTER TABLE public.portal_proposals
  DROP CONSTRAINT portal_proposals_monthly_terms_check,
  ADD CONSTRAINT portal_proposals_monthly_terms_check CHECK (
    char_length(monthly_terms) <= 600 AND (monthly_minor = 0 OR char_length(monthly_terms) > 0)
  );

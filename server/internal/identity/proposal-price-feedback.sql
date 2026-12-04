ALTER TABLE public.portal_proposals
  ADD COLUMN catalogue_price_key text CHECK (catalogue_price_key ~ '^[0-9a-f]{64}$'),
  ADD COLUMN catalogue_one_time_minor bigint CHECK (catalogue_one_time_minor BETWEEN 0 AND 1000000000),
  ADD COLUMN catalogue_monthly_minor bigint CHECK (catalogue_monthly_minor BETWEEN 0 AND 1000000000),
  ADD CONSTRAINT portal_proposal_complete_catalogue_price CHECK (
    num_nonnulls(catalogue_price_key,catalogue_one_time_minor,catalogue_monthly_minor) IN (0,3)
  );

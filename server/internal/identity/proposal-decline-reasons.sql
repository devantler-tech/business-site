ALTER TABLE public.portal_proposal_declines ADD COLUMN reason text
  CONSTRAINT portal_proposal_declines_reason_check CHECK (reason IN ('price','fit','timing','alternative','other'));

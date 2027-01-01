-- Existing retries have no recorded category until the next definite failure.
ALTER TABLE public.portal_invoice_mails
  ADD COLUMN last_failure text NOT NULL DEFAULT '';

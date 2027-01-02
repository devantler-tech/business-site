ALTER TABLE public.portal_invoice_mails
  ADD COLUMN pdf_failed_attempts integer NOT NULL DEFAULT 0
  CHECK (pdf_failed_attempts BETWEEN 0 AND 3);

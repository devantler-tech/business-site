-- Hosted order confirmations carry the processing agreement in addition to the terms.
ALTER TABLE public.portal_mail_outbox
  DROP CONSTRAINT portal_mail_outbox_body_check,
  ADD CONSTRAINT portal_mail_outbox_body_check CHECK (
    char_length(body) BETWEEN 1 AND CASE WHEN kind='order-confirmation' THEN 262144 ELSE 20000 END
  );

-- Leave earlier mail rows intact. English orders may include both complete
-- agreements while receipts keep their existing bound.
ALTER TABLE public.portal_mail_outbox
  DROP CONSTRAINT portal_mail_outbox_body_check,
  ADD CONSTRAINT portal_mail_outbox_body_check CHECK (
    char_length(body) BETWEEN 1 AND CASE WHEN kind='order-confirmation' THEN 32000 ELSE 20000 END
  );

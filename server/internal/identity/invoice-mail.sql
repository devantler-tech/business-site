-- The customer chooses whether card invoices are emailed, and where. An empty
-- address means the contact address.
ALTER TABLE portal_contacts
  ADD COLUMN invoice_emails boolean NOT NULL DEFAULT true,
  ADD COLUMN invoice_email text NOT NULL DEFAULT '' CHECK (length(invoice_email)<=254);

-- One email per paid card charge, queued with the payment. An attempt is saved
-- as unconfirmed before it is made, so a lost reply never sends an invoice twice.
CREATE TABLE portal_invoice_mails (
  order_id text NOT NULL,
  period text NOT NULL,
  state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','unconfirmed','sent','declined')),
  failed_attempts smallint NOT NULL DEFAULT 0 CHECK (failed_attempts BETWEEN 0 AND 4),
  retry_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY (order_id,period),
  FOREIGN KEY (order_id,period) REFERENCES portal_order_charges(order_id,period)
);
CREATE INDEX portal_invoice_mails_queue ON portal_invoice_mails(retry_at) WHERE state='queued';

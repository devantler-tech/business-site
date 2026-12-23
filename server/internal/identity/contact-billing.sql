-- Billing details the customer gives for the Numina contact. An empty country is
-- not answered yet; 'other' is outside Denmark, which the operator handles.
ALTER TABLE portal_contacts
  ADD COLUMN billing_country text NOT NULL DEFAULT '' CHECK (billing_country IN ('','DK','other')),
  ADD COLUMN cvr text NOT NULL DEFAULT '' CHECK (cvr ~ '^([0-9]{8})?$'),
  ADD COLUMN street text NOT NULL DEFAULT '' CHECK (length(street)<=160),
  ADD COLUMN zip text NOT NULL DEFAULT '' CHECK (length(zip)<=16),
  ADD COLUMN city text NOT NULL DEFAULT '' CHECK (length(city)<=80),
  ADD CONSTRAINT portal_contact_danish_address CHECK (
    billing_country<>'DK' OR (length(street)>0 AND zip ~ '^[0-9]{4}$' AND length(city)>0)
  );

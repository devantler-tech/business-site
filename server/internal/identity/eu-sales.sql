-- Customers in other EU countries. A company gives its VAT number, which starts
-- with its own country's prefix; Greece uses EL. 'other' is outside the EU.
ALTER TABLE portal_contacts
  DROP CONSTRAINT portal_contacts_billing_country_check,
  ADD CONSTRAINT portal_contacts_billing_country_check CHECK (billing_country IN ('','DK','other',
    'AT','BE','BG','CY','CZ','DE','EE','ES','FI','FR','GR','HR','HU','IE','IT','LT','LU','LV','MT','NL','PL','PT','RO','SE','SI','SK')),
  ADD COLUMN vat_number text NOT NULL DEFAULT '' CHECK (vat_number ~ '^([A-Z]{2}[0-9A-Z+*]{2,12})?$'),
  ADD CONSTRAINT portal_contact_eu_address CHECK (
    billing_country IN ('','DK','other') OR (length(street)>0 AND length(zip)>0 AND length(city)>0)
  ),
  ADD CONSTRAINT portal_contact_vat_country CHECK (
    vat_number='' OR (billing_country NOT IN ('','DK','other')
      AND left(vat_number,2)=CASE billing_country WHEN 'GR' THEN 'EL' ELSE billing_country END)
  );

-- The VAT treatment an order was placed with, and for reverse charge the check of
-- the customer's VAT number behind it. An eu-reverse order's amounts are without VAT.
ALTER TABLE portal_orders
  ADD COLUMN vat_treatment text NOT NULL DEFAULT 'danish' CHECK (vat_treatment IN ('danish','eu-private','eu-reverse')),
  ADD COLUMN vat_country text NOT NULL DEFAULT '',
  ADD COLUMN vat_number text NOT NULL DEFAULT '',
  ADD COLUMN vat_name text NOT NULL DEFAULT '' CHECK (length(vat_name)<=300),
  ADD COLUMN vat_checked_at timestamptz,
  ADD COLUMN vat_check_reference text NOT NULL DEFAULT '' CHECK (length(vat_check_reference)<=100),
  ADD CONSTRAINT portal_order_vat CHECK (
    CASE vat_treatment
      WHEN 'danish' THEN vat_country='' AND vat_number='' AND vat_name='' AND vat_checked_at IS NULL AND vat_check_reference=''
      WHEN 'eu-private' THEN collection='card' AND vat_country ~ '^[A-Z]{2}$' AND vat_country<>'DK'
        AND vat_number='' AND vat_name='' AND vat_checked_at IS NULL AND vat_check_reference=''
      ELSE collection='card' AND vat_country ~ '^[A-Z]{2}$' AND vat_country<>'DK'
        AND vat_number ~ '^[A-Z]{2}[0-9A-Z+*]{2,12}$' AND vat_checked_at IS NOT NULL
    END
  );

-- The Stripe customer whose invoices carry a reverse charge order's VAT number.
ALTER TABLE portal_card_checkouts
  ADD COLUMN customer_id text NOT NULL DEFAULT '' CHECK (customer_id ~ '^(cus_[A-Za-z0-9_]{1,250})?$');

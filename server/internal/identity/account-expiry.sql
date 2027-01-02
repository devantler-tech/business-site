-- A return followed by a new closure needs its own warning. Keep only a
-- fingerprint of the verified address and provider identity until removal.
CREATE TABLE public.portal_account_expiry_warnings (
    membership_event uuid PRIMARY KEY REFERENCES public.portal_customer_account_closures ON DELETE CASCADE,
    binding bytea CHECK (octet_length(binding) = 32),
    delete_on date,
    state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','unconfirmed','sent')),
    retry_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    failed_attempts integer NOT NULL DEFAULT 0 CHECK (failed_attempts BETWEEN 0 AND 4),
    CHECK (state='queued' OR (binding IS NOT NULL AND delete_on IS NOT NULL))
);

-- Only automated requests have a receipt. It survives the directory entry
-- and closure history. Drop the address as soon as the relay accepts it.
CREATE TABLE public.portal_account_expiry_receipts (
    issuer text NOT NULL,
    subject text NOT NULL,
    membership_event uuid NOT NULL UNIQUE,
    recipient text CHECK (length(recipient) BETWEEN 1 AND 254),
    language text NOT NULL CHECK (language IN ('en','da')),
    state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','unconfirmed','sent')),
    retry_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    failed_attempts integer NOT NULL DEFAULT 0 CHECK (failed_attempts BETWEEN 0 AND 4),
    PRIMARY KEY (issuer,subject),
    FOREIGN KEY (issuer,subject) REFERENCES public.portal_customer_deletions ON DELETE CASCADE,
    CHECK ((state='sent') = (recipient IS NULL))
);

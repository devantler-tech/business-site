-- Older and operator/provider cancellations have no client confirmation.
ALTER TABLE portal_order_ends
  ADD COLUMN client_confirmation text
  CHECK (client_confirmation IS NULL OR
    (source = 'client' AND octet_length(client_confirmation) BETWEEN 1 AND 4096));

ALTER TABLE portal_addon_ends
  ADD COLUMN client_confirmation text
  CHECK (client_confirmation IS NULL OR octet_length(client_confirmation) BETWEEN 1 AND 4096);

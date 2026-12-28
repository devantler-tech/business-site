-- The operator can record that an email to a customer came back (#1781). A row names the
-- kind of email and the day, never the address or the message. It is removed when the
-- address is corrected or the operator has handled it, and it goes with the contact.
CREATE TABLE public.portal_returned_emails (
  client_id text NOT NULL REFERENCES public.portal_contacts(client_id) ON DELETE CASCADE,
  kind text NOT NULL CHECK (kind IN ('offer','order','invoice','other')),
  returned_on date NOT NULL,
  PRIMARY KEY (client_id,kind,returned_on)
);
REVOKE ALL ON public.portal_returned_emails FROM PUBLIC;

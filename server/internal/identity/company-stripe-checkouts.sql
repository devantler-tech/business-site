ALTER TABLE public.portal_orders
  ADD COLUMN company_test_checkout boolean NOT NULL DEFAULT false,
  ADD CONSTRAINT portal_company_stripe_order_requires_internal_funding
    CHECK (NOT company_test_checkout OR (collection='internal' AND client_id='devantler-tech')),
  ADD CONSTRAINT portal_company_stripe_order_binding UNIQUE (id,internal_funding_workspace,company_test_checkout);

CREATE TABLE public.portal_company_stripe_checkout_intents (
  order_id text NOT NULL,
  workspace_id text GENERATED ALWAYS AS ('devantler-tech'::text) STORED,
  company_test_checkout boolean GENERATED ALWAYS AS (true) STORED,
  purpose text NOT NULL CHECK (purpose IN ('one-time','monthly')),
  attempt integer NOT NULL CHECK (attempt>0),
  stripe_key text NOT NULL UNIQUE CHECK (stripe_key ~ '^portal-company-[A-Z2-7]{26}$'),
  selection jsonb NOT NULL CHECK (jsonb_typeof(selection)='object'),
  expected_minor bigint NOT NULL CHECK (expected_minor BETWEEN 1 AND 1000000000),
  prepared_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY (order_id,purpose,attempt),
  FOREIGN KEY (order_id,workspace_id,company_test_checkout)
    REFERENCES public.portal_orders(id,internal_funding_workspace,company_test_checkout) ON DELETE CASCADE
);
REVOKE ALL ON public.portal_company_stripe_checkout_intents FROM PUBLIC;

CREATE TABLE public.portal_company_stripe_checkouts (
  session_id text PRIMARY KEY CHECK (session_id ~ '^cs_test_[A-Za-z0-9_]{1,250}$'),
  order_id text NOT NULL,
  purpose text NOT NULL,
  attempt integer NOT NULL,
  checkout_url text CHECK (checkout_url ~ '^https://checkout[.]stripe[.]com/'),
  expires_at timestamptz NOT NULL,
  state text NOT NULL DEFAULT 'open' CHECK (state IN ('open','processing','closed','paid')),
  paid_at timestamptz,
  subscription_id text UNIQUE CHECK (subscription_id ~ '^sub_[A-Za-z0-9_]{1,250}$'),
  CHECK (state<>'open' OR checkout_url IS NOT NULL),
  CHECK ((paid_at IS NOT NULL)=(state='paid')),
  CHECK (subscription_id IS NULL OR purpose='monthly'),
  UNIQUE (order_id,purpose,attempt),
  UNIQUE (session_id,purpose),
  FOREIGN KEY (order_id,purpose,attempt)
    REFERENCES public.portal_company_stripe_checkout_intents(order_id,purpose,attempt) ON DELETE CASCADE
);

CREATE UNIQUE INDEX portal_company_stripe_checkouts_one_paid
  ON public.portal_company_stripe_checkouts(order_id,purpose) WHERE state='paid';
REVOKE ALL ON public.portal_company_stripe_checkouts FROM PUBLIC;

CREATE TABLE public.portal_company_stripe_invoices (
  invoice_id text PRIMARY KEY CHECK (invoice_id ~ '^in_[A-Za-z0-9_]{1,250}$'),
  session_id text NOT NULL,
  purpose text GENERATED ALWAYS AS ('monthly'::text) STORED,
  billing_month date NOT NULL CHECK (EXTRACT(DAY FROM billing_month)=1),
  amount_minor bigint NOT NULL CHECK (amount_minor BETWEEN 1 AND 1000000000),
  paid_at timestamptz NOT NULL,
  UNIQUE (session_id,billing_month),
  FOREIGN KEY (session_id,purpose) REFERENCES public.portal_company_stripe_checkouts(session_id,purpose) ON DELETE CASCADE
);
REVOKE ALL ON public.portal_company_stripe_invoices FROM PUBLIC;

-- A confirmed company billing cycle can make Pace work eligible.
CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed
    AFTER INSERT OR UPDATE OR DELETE ON public.portal_company_stripe_checkouts
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION public.portal_record_work_queue_revision();

CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed
    AFTER INSERT OR UPDATE OR DELETE ON public.portal_company_stripe_invoices
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION public.portal_record_work_queue_revision();

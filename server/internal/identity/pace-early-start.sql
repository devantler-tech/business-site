-- Pace starts at the next renewal after its project is complete.
-- The buyer expressly asks for that start, so the withdrawal period no longer
-- delays it. Existing agreements keep the start they were sold with.
ALTER TABLE public.portal_pace_agreements
  ADD COLUMN early_start_at timestamptz,
  ADD CONSTRAINT paid_pace_early_start CHECK (early_start_at IS NULL OR (notice_required AND early_start_at=accepted_at));

-- A withdrawn change has to be undone at Stripe, also when its confirmation was
-- lost, so this refers to the intent and not to a confirmed application. The
-- renewal month is fixed with the withdrawal, so a retry repeats one request.
CREATE TABLE public.portal_card_pace_reversions (
  change_id text PRIMARY KEY REFERENCES public.portal_card_pace_intents(change_id) ON DELETE CASCADE,
  renew_month date NOT NULL CHECK (extract(day FROM renew_month) = 1)
);
CREATE TABLE public.portal_card_pace_reversion_applications (
  change_id text PRIMARY KEY REFERENCES public.portal_card_pace_reversions(change_id) ON DELETE CASCADE,
  applied_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
REVOKE ALL ON public.portal_card_pace_reversions,public.portal_card_pace_reversion_applications FROM PUBLIC;

-- The Pace a customer chose at checkout. It is no part of the order's price and
-- becomes an agreement once the project is complete.
CREATE TABLE public.portal_order_pace_choices (
  order_id text PRIMARY KEY REFERENCES public.portal_orders(id) ON DELETE CASCADE,
  addon_id text NOT NULL CHECK (addon_id IN ('pace-slow','pace-medium','pace-fast')),
  addon_minor bigint NOT NULL CHECK (addon_minor > 0 AND addon_minor % 100 = 0),
  early_start_at timestamptz NOT NULL,
  lang text NOT NULL CHECK (lang IN ('en','da')),
  portal text NOT NULL CHECK (char_length(portal) BETWEEN 1 AND 2048),
  terms_sha256 public.portal_consent_hash NOT NULL
);
REVOKE ALL ON public.portal_order_pace_choices FROM PUBLIC;

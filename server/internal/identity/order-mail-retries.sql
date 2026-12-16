CREATE TABLE public.portal_order_mail_retries (
  outbox_id text UNIQUE REFERENCES public.portal_mail_outbox(id) ON DELETE CASCADE,
  pace_change_id text UNIQUE REFERENCES public.portal_pace_changes(id) ON DELETE CASCADE,
  pace_withdrawal_id text UNIQUE REFERENCES public.portal_pace_withdrawals(id) ON DELETE CASCADE,
  message_key text GENERATED ALWAYS AS (
    coalesce('order:' || outbox_id, 'confirmation:' || pace_change_id, 'withdrawal:' || pace_withdrawal_id)
  ) STORED PRIMARY KEY,
  failed_attempts smallint NOT NULL DEFAULT 1 CHECK (failed_attempts BETWEEN 1 AND 4),
  retry_at timestamptz NOT NULL,
  CHECK (num_nonnulls(outbox_id,pace_change_id,pace_withdrawal_id)=1)
);

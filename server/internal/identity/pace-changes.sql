CREATE TABLE portal_pace_changes (
  id portal_consent_key PRIMARY KEY,
  order_id text NOT NULL REFERENCES portal_orders(id) ON DELETE CASCADE,
  addon_id text NOT NULL CHECK (addon_id IN ('pace-slow', 'pace-medium', 'pace-fast', 'pace-none')),
  addon_minor bigint NOT NULL CHECK (
    (addon_id = 'pace-none' AND addon_minor = 0)
    OR (addon_id <> 'pace-none' AND addon_minor > 0 AND addon_minor % 100 = 0)
  ),
  monthly_minor bigint NOT NULL CHECK (monthly_minor >= addon_minor AND monthly_minor % 100 = 0),
  effective_month date NOT NULL CHECK (extract(day FROM effective_month) = 1),
  accepted_at timestamptz NOT NULL,
  issuer text NOT NULL,
  subject text NOT NULL,
  lang text NOT NULL CHECK (lang IN ('en', 'da')),
  review_sha256 portal_consent_hash NOT NULL,
  terms_sha256 portal_consent_hash NOT NULL,
  recipient text NOT NULL CHECK (char_length(recipient) BETWEEN 1 AND 254),
  mail_subject text NOT NULL CHECK (char_length(mail_subject) BETWEEN 1 AND 255),
  mail_body text NOT NULL CHECK (char_length(mail_body) BETWEEN 1 AND 262144),
  UNIQUE (order_id, review_sha256)
);

CREATE INDEX portal_pace_changes_by_acceptance ON portal_pace_changes (order_id, accepted_at, id COLLATE "C");

CREATE TABLE portal_pace_withdrawals (
  id portal_consent_key PRIMARY KEY,
  change_id text NOT NULL UNIQUE REFERENCES portal_pace_changes(id) ON DELETE CASCADE,
  withdrawn_at timestamptz NOT NULL,
  issuer text NOT NULL,
  subject text NOT NULL,
  recipient text NOT NULL CHECK (char_length(recipient) BETWEEN 1 AND 254),
  mail_subject text NOT NULL CHECK (char_length(mail_subject) BETWEEN 1 AND 255),
  mail_body text NOT NULL CHECK (char_length(mail_body) BETWEEN 1 AND 20000)
);

CREATE TABLE portal_pace_mail_deliveries (
  change_id text NOT NULL REFERENCES portal_pace_changes(id) ON DELETE CASCADE,
  kind text NOT NULL CHECK (kind IN ('confirmation', 'withdrawal')),
  delivered_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY (change_id, kind)
);

-- A confirmed change or withdrawal can change eligibility for future work.
CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed
    AFTER INSERT OR UPDATE OR DELETE ON public.portal_pace_changes
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION public.portal_record_work_queue_revision();

CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed
    AFTER INSERT OR UPDATE OR DELETE ON public.portal_pace_withdrawals
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION public.portal_record_work_queue_revision();

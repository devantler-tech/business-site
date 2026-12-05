CREATE TABLE public.portal_review_invitation_queue (
    issuer text NOT NULL,
    subject text NOT NULL,
    handoff_event bigint UNIQUE REFERENCES public.portal_project_handoffs(finished_event) ON DELETE SET NULL,
    reference uuid NOT NULL UNIQUE DEFAULT gen_random_uuid(),
    verified_at timestamptz NOT NULL,
    PRIMARY KEY (issuer, subject)
);
REVOKE ALL ON public.portal_review_invitation_queue FROM PUBLIC;

CREATE FUNCTION public.portal_queue_verified_review_invitation() RETURNS trigger
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    recipient record;
BEGIN
    -- The recorded order fixes the recipient. The outcome and payment state do not filter invitations.
    SELECT o.client_issuer AS issuer, o.client_subject AS subject
      INTO recipient
    FROM public.portal_orders o
    JOIN public.portal_work_events e ON e.seq = NEW.finished_event
    WHERE (o.request_id, o.client_id) = (NEW.request_id, NEW.client_id)
      AND o.collection IN ('invoice', 'card')
      AND o.client_id NOT IN ('devantler-tech', 'preview-demo')
      AND o.client_issuer = e.operator_issuer
      AND o.client_subject <> e.operator_subject;
    IF NOT FOUND THEN RETURN NEW; END IF;

    -- Acquire the same lock as deletion before reading its tombstone.
    PERFORM pg_advisory_xact_lock(hashtextextended('portal-review-account:' || recipient.issuer || ' ' || recipient.subject, 0));
    INSERT INTO public.portal_review_invitation_queue(issuer, subject, handoff_event, verified_at)
    SELECT recipient.issuer, recipient.subject, NEW.finished_event, NEW.verified_at
    WHERE NOT EXISTS (SELECT 1 FROM public.portal_customer_deletions d WHERE (d.issuer, d.subject) = (recipient.issuer, recipient.subject))
      AND NOT EXISTS (SELECT 1 FROM public.portal_review_invitation_opt_outs p WHERE (p.issuer, p.subject) = (recipient.issuer, recipient.subject))
      AND NOT EXISTS (SELECT 1 FROM public.portal_memberships m
          WHERE (m.issuer, m.subject, m.role) = (recipient.issuer, recipient.subject, 'operator'))
    ON CONFLICT (issuer, subject) DO NOTHING;
    RETURN NEW;
END;
$$;
REVOKE ALL ON FUNCTION public.portal_queue_verified_review_invitation() FROM PUBLIC;
CREATE TRIGGER portal_queue_verified_review_invitation
AFTER INSERT ON public.portal_project_handoffs
FOR EACH ROW WHEN (current_setting('portal.queue_review_invitation', true) = 'on')
EXECUTE FUNCTION public.portal_queue_verified_review_invitation();

CREATE FUNCTION public.portal_confirm_handoff_and_queue_review(
    project text, workspace text, actor_issuer text, actor_subject text, actor_incarnation uuid,
    expected_ready bigint, expected_seen bigint, event_key text, verified_outcome text
) RETURNS text
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    previous text := current_setting('portal.queue_review_invitation', true);
    result text;
BEGIN
    -- Only a new insert fires the trigger. Keep all handoff authorization in its existing function.
    PERFORM set_config('portal.queue_review_invitation', 'on', true);
    result := public.portal_confirm_project_handoff(project, workspace, actor_issuer, actor_subject, actor_incarnation,
        expected_ready, expected_seen, event_key, verified_outcome);
    PERFORM set_config('portal.queue_review_invitation', coalesce(previous, ''), true);
    RETURN result;
END;
$$;
REVOKE ALL ON FUNCTION public.portal_confirm_handoff_and_queue_review(text,text,text,text,uuid,bigint,bigint,text,text) FROM PUBLIC;

CREATE OR REPLACE FUNCTION public.portal_remove_review_invitation_preference() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = '' AS $$
BEGIN
    PERFORM pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended('portal-review-account:' || NEW.issuer || ' ' || NEW.subject, 0));
    DELETE FROM public.portal_review_invitation_queue WHERE issuer = NEW.issuer AND subject = NEW.subject;
    DELETE FROM public.portal_review_invitation_opt_outs WHERE issuer = NEW.issuer AND subject = NEW.subject;
    RETURN NEW;
END;
$$;

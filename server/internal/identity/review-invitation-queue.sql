CREATE TABLE public.portal_review_invitation_queue (
    issuer text NOT NULL,
    subject text NOT NULL,
    handoff_event bigint UNIQUE REFERENCES public.portal_project_handoffs(finished_event) ON DELETE SET NULL,
    reference uuid NOT NULL UNIQUE DEFAULT gen_random_uuid(),
    verified_at timestamptz NOT NULL,
    PRIMARY KEY (issuer, subject)
);
REVOKE ALL ON public.portal_review_invitation_queue FROM PUBLIC;

CREATE FUNCTION public.portal_confirm_handoff_and_queue_review(
    project text, workspace text, actor_issuer text, actor_subject text, actor_incarnation uuid,
    expected_ready bigint, expected_seen bigint, event_key text, verified_outcome text
) RETURNS text
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    was_verified boolean;
    result text;
    recipient record;
BEGIN
    IF current_setting('transaction_isolation') <> 'read committed' THEN
        RETURN 'conflict';
    END IF;
    -- Keep the authorization and lock order of the ordinary handoff transaction.
    PERFORM m.incarnation
    FROM public.portal_memberships m
    WHERE (m.incarnation, m.issuer, m.subject, m.role) = (actor_incarnation, actor_issuer, actor_subject, 'operator')
      AND NOT m.revoked
    FOR SHARE OF m;
    IF NOT FOUND THEN RETURN 'denied'; END IF;
    IF NOT EXISTS (SELECT 1 FROM public.portal_requests q WHERE (q.id, q.client_id) = (project, workspace)) THEN
        RETURN 'missing';
    END IF;
    PERFORM public.portal_lock_work_slot(project, workspace, NULL, NULL);
    SELECT EXISTS (SELECT 1 FROM public.portal_project_handoffs h WHERE (h.request_id, h.client_id) = (project, workspace))
      INTO was_verified;
    result := public.portal_confirm_project_handoff(project, workspace, actor_issuer, actor_subject, actor_incarnation,
        expected_ready, expected_seen, event_key, verified_outcome);
    IF result <> 'recorded' OR was_verified THEN RETURN result; END IF;

    -- The recorded order fixes the recipient. The outcome and payment state do not filter invitations.
    SELECT o.client_issuer AS issuer, o.client_subject AS subject, h.finished_event, h.verified_at
      INTO recipient
    FROM public.portal_project_handoffs h
    JOIN public.portal_orders o ON (o.request_id, o.client_id) = (h.request_id, h.client_id)
    WHERE (h.request_id, h.client_id) = (project, workspace)
      AND o.collection IN ('invoice', 'card')
      AND o.client_id NOT IN ('devantler-tech', 'preview-demo')
      AND o.client_issuer = actor_issuer
      AND o.client_subject <> actor_subject;
    IF NOT FOUND THEN RETURN result; END IF;

    -- Acquire the same lock as deletion before reading its tombstone.
    PERFORM pg_advisory_xact_lock(hashtextextended('portal-review-account:' || recipient.issuer || ' ' || recipient.subject, 0));
    INSERT INTO public.portal_review_invitation_queue(issuer, subject, handoff_event, verified_at)
    SELECT recipient.issuer, recipient.subject, recipient.finished_event, recipient.verified_at
    WHERE NOT EXISTS (SELECT 1 FROM public.portal_customer_deletions d WHERE (d.issuer, d.subject) = (recipient.issuer, recipient.subject))
      AND NOT EXISTS (SELECT 1 FROM public.portal_review_invitation_opt_outs p WHERE (p.issuer, p.subject) = (recipient.issuer, recipient.subject))
      AND NOT EXISTS (SELECT 1 FROM public.portal_memberships m
          WHERE (m.issuer, m.subject, m.role) = (recipient.issuer, recipient.subject, 'operator'))
    ON CONFLICT (issuer, subject) DO NOTHING;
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

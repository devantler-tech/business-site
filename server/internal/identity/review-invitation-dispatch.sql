ALTER TABLE public.portal_review_invitation_queue
    ADD COLUMN attempt_count integer NOT NULL DEFAULT 0 CHECK (attempt_count BETWEEN 0 AND 3),
    ADD COLUMN attempt_started_at timestamptz,
    ADD COLUMN submitted_at timestamptz,
    ADD COLUMN retry_at timestamptz NOT NULL DEFAULT '-infinity',
    ADD CHECK (submitted_at IS NULL OR (attempt_started_at IS NOT NULL AND submitted_at >= attempt_started_at));

CREATE FUNCTION public.portal_lock_review_invitation_objection() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
BEGIN
    PERFORM pg_advisory_xact_lock(hashtextextended('portal-review-account:' || NEW.issuer || ' ' || NEW.subject, 0));
    RETURN NEW;
END;
$$;
REVOKE ALL ON FUNCTION public.portal_lock_review_invitation_objection() FROM PUBLIC;
CREATE TRIGGER portal_lock_review_invitation_objection
BEFORE INSERT ON public.portal_review_invitation_opt_outs
FOR EACH ROW EXECUTE FUNCTION public.portal_lock_review_invitation_objection();

CREATE FUNCTION public.portal_review_invitation_pending(candidate public.portal_review_invitation_queue)
RETURNS boolean LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
    SELECT candidate.attempt_started_at IS NULL AND candidate.attempt_count < 3
      AND candidate.retry_at <= clock_timestamp()
      AND EXISTS (
          SELECT 1 FROM public.portal_project_handoffs h JOIN public.portal_orders o
            ON (o.request_id, o.client_id) = (h.request_id, h.client_id)
          WHERE h.finished_event = candidate.handoff_event AND h.verified_at = candidate.verified_at
            AND (o.client_issuer, o.client_subject) = (candidate.issuer, candidate.subject)
            AND o.collection IN ('invoice', 'card') AND o.client_id NOT IN ('devantler-tech', 'preview-demo')
      )
      AND NOT EXISTS (SELECT 1 FROM public.portal_customer_deletions d WHERE (d.issuer, d.subject) = (candidate.issuer, candidate.subject))
      AND NOT EXISTS (SELECT 1 FROM public.portal_review_invitation_opt_outs p WHERE (p.issuer, p.subject) = (candidate.issuer, candidate.subject))
      AND NOT EXISTS (SELECT 1 FROM public.portal_memberships m
          WHERE (m.issuer, m.subject, m.role) = (candidate.issuer, candidate.subject, 'operator'))
$$;
REVOKE ALL ON FUNCTION public.portal_review_invitation_pending(public.portal_review_invitation_queue) FROM PUBLIC;

CREATE FUNCTION public.portal_review_invitation_candidates(broker_issuer text)
RETURNS TABLE (reference text, subject text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
    SELECT q.reference::text, q.subject
    FROM public.portal_review_invitation_queue q
    WHERE q.issuer = broker_issuer AND public.portal_review_invitation_pending(q)
    ORDER BY q.verified_at, q.reference LIMIT 20
$$;
REVOKE ALL ON FUNCTION public.portal_review_invitation_candidates(text) FROM PUBLIC;

CREATE FUNCTION public.portal_prepare_review_invitation(ref uuid, account_issuer text, account_subject text, verified_address boolean)
RETURNS integer LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    attempt integer;
BEGIN
    IF current_setting('transaction_isolation') <> 'read committed' OR verified_address IS NULL THEN RETURN 0; END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended('portal-review-account:' || account_issuer || ' ' || account_subject, 0));
    UPDATE public.portal_review_invitation_queue q
    SET attempt_count = q.attempt_count + CASE WHEN verified_address THEN 1 ELSE 0 END,
        attempt_started_at = CASE WHEN verified_address THEN clock_timestamp() END,
        retry_at = CASE WHEN verified_address THEN q.retry_at ELSE clock_timestamp() + interval '15 minutes' END
    WHERE (q.reference, q.issuer, q.subject) = (ref, account_issuer, account_subject)
      AND public.portal_review_invitation_pending(q)
    RETURNING CASE WHEN verified_address THEN q.attempt_count ELSE 0 END INTO attempt;
    RETURN coalesce(attempt, 0);
END;
$$;
REVOKE ALL ON FUNCTION public.portal_prepare_review_invitation(uuid,text,text,boolean) FROM PUBLIC;

CREATE FUNCTION public.portal_finish_review_invitation(ref uuid, attempt integer, was_submitted boolean)
RETURNS boolean LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
BEGIN
    IF was_submitted IS NULL THEN RETURN false; END IF;
    UPDATE public.portal_review_invitation_queue q
    SET submitted_at = CASE WHEN was_submitted THEN clock_timestamp() END,
        attempt_started_at = CASE WHEN was_submitted THEN q.attempt_started_at END,
        retry_at = CASE WHEN was_submitted THEN q.retry_at ELSE clock_timestamp() + interval '15 minutes' END
    WHERE q.reference = ref AND q.attempt_count = attempt
      AND q.attempt_started_at IS NOT NULL AND q.submitted_at IS NULL;
    RETURN FOUND;
END;
$$;
REVOKE ALL ON FUNCTION public.portal_finish_review_invitation(uuid,integer,boolean) FROM PUBLIC;

ALTER TABLE public.portal_workspace_invitation_notices
  ADD COLUMN attempt_count smallint NOT NULL DEFAULT 0 CHECK (attempt_count BETWEEN 0 AND 3),
  ADD COLUMN submission_unconfirmed boolean NOT NULL DEFAULT false,
  ADD CHECK (NOT submission_unconfirmed OR (attempt_count > 0 AND last_attempt_at IS NOT NULL));

-- An earlier worker did not record the outcome of an unsuccessful attempt.
UPDATE public.portal_workspace_invitation_notices n
SET attempt_count = 1, submission_unconfirmed = true
WHERE NOT n.native_setup AND n.last_attempt_at IS NOT NULL
  AND NOT EXISTS (
    SELECT 1 FROM public.portal_workspace_invitation_deliveries d
    WHERE d.invitation_digest = n.invitation_digest
  );

-- An older worker can still be running during rollout. It updates this
-- timestamp before submitting, so reject its attempt on a held notice.
CREATE FUNCTION public.portal_guard_workspace_invitation_attempt() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog,pg_temp AS $$
BEGIN
    IF OLD.submission_unconfirmed OR OLD.attempt_count >= 3 THEN
        RAISE EXCEPTION 'workspace invitation delivery is not retryable' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END;
$$;
REVOKE ALL ON FUNCTION public.portal_guard_workspace_invitation_attempt() FROM PUBLIC;

CREATE TRIGGER portal_guard_workspace_invitation_attempt
BEFORE UPDATE OF last_attempt_at ON public.portal_workspace_invitation_notices
FOR EACH ROW EXECUTE FUNCTION public.portal_guard_workspace_invitation_attempt();

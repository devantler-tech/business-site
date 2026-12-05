ALTER TABLE public.portal_workspace_invitation_notices
  ADD COLUMN attempt_count smallint NOT NULL DEFAULT 0 CHECK (attempt_count BETWEEN 0 AND 3),
  ADD COLUMN submission_unconfirmed boolean NOT NULL DEFAULT false,
  ADD CHECK (attempt_count = 0 OR last_attempt_at IS NOT NULL);

-- An earlier worker could submit the message before its attempt rolled back.
-- A missing timestamp therefore cannot establish that the message was never sent.
UPDATE public.portal_workspace_invitation_notices n
SET attempt_count = CASE WHEN n.last_attempt_at IS NOT NULL THEN 1 ELSE 0 END,
    submission_unconfirmed = true
WHERE NOT n.native_setup
  AND NOT EXISTS (
    SELECT 1 FROM public.portal_workspace_invitation_deliveries d
    WHERE d.invitation_digest = n.invitation_digest
  );

-- During rollout, only the worker that reserves an attempt durably may send.
CREATE FUNCTION public.portal_guard_workspace_invitation_attempt() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog,pg_temp AS $$
BEGIN
    IF OLD.submission_unconfirmed OR OLD.attempt_count >= 3
        OR NOT NEW.submission_unconfirmed OR NEW.attempt_count <> OLD.attempt_count + 1 THEN
        RAISE EXCEPTION 'workspace invitation delivery is not retryable' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END;
$$;
REVOKE ALL ON FUNCTION public.portal_guard_workspace_invitation_attempt() FROM PUBLIC;

CREATE TRIGGER portal_guard_workspace_invitation_attempt
BEFORE UPDATE OF last_attempt_at ON public.portal_workspace_invitation_notices
FOR EACH ROW EXECUTE FUNCTION public.portal_guard_workspace_invitation_attempt();

ALTER TABLE public.portal_workspace_invitation_notices
  ADD COLUMN operator_retry boolean NOT NULL DEFAULT false,
  DROP CONSTRAINT portal_workspace_invitation_notices_attempt_count_check,
  ADD CONSTRAINT portal_workspace_invitation_attempt_limit
    CHECK (attempt_count BETWEEN 0 AND 3 + operator_retry::int AND (NOT operator_retry OR attempt_count >= 3));

CREATE OR REPLACE FUNCTION public.portal_guard_workspace_invitation_attempt() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog,pg_temp AS $$
BEGIN
    IF OLD.submission_unconfirmed OR OLD.attempt_count >= 3 + OLD.operator_retry::int
        OR NOT NEW.submission_unconfirmed OR NEW.attempt_count <> OLD.attempt_count + 1 THEN
        RAISE EXCEPTION 'workspace invitation delivery is not retryable' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END;
$$;

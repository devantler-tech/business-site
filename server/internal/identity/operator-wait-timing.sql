-- Return only completed operator waits for the selected workspace and period.
CREATE FUNCTION public.portal_operator_wait_timing(
    workspace text, period_start timestamptz, period_end timestamptz,
    viewer_issuer text, viewer_subject text, viewer_incarnation uuid
) RETURNS TABLE (completed bigint, typical_minutes bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
    WITH authorized AS (
        SELECT 1 FROM public.portal_memberships m
        WHERE (m.issuer,m.subject,m.incarnation) = (viewer_issuer,viewer_subject,viewer_incarnation)
          AND m.role = 'operator' AND NOT m.revoked
          AND isfinite(period_start) AND isfinite(period_end) AND period_start < period_end
    ), states AS (
        SELECT o.id AS order_key, e.seq, e.recorded_at,
               (e.kind = 'held' AND e.reason = 'operator') AS waiting
        FROM authorized
        CROSS JOIN public.portal_orders o
        JOIN public.portal_work_events e ON (e.request_id,e.client_id) = (o.request_id,o.client_id)
        WHERE o.client_id = workspace AND e.authorization_id IS NULL
          AND e.kind IN ('held','ready','resumed','finished')
          AND isfinite(o.placed_at) AND isfinite(e.recorded_at)
          AND e.recorded_at >= o.placed_at AND e.recorded_at < least(period_end,statement_timestamp())
    ), changes AS (
        SELECT *, lag(waiting,1,false) OVER (PARTITION BY order_key ORDER BY seq) AS previously_waiting
        FROM states
    ), intervals AS (
        SELECT waiting, recorded_at AS starts_at,
               lead(recorded_at) OVER (PARTITION BY order_key ORDER BY seq) AS ends_at
        FROM changes
        WHERE waiting <> previously_waiting
    )
    SELECT count(*), floor(percentile_cont(0.5) WITHIN GROUP (
        ORDER BY extract(epoch FROM ends_at-starts_at)::double precision/60
    ))::bigint
    FROM intervals
    WHERE waiting AND ends_at >= starts_at AND ends_at >= period_start
    HAVING count(*) > 0
$$;
REVOKE ALL ON FUNCTION public.portal_operator_wait_timing(text,timestamptz,timestamptz,text,text,uuid) FROM PUBLIC;

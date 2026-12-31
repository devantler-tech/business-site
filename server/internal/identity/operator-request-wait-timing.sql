-- Both readers use the same event transitions, scoped to one order's request.
CREATE FUNCTION public.portal_completed_operator_waits(
    project text, workspace text, order_placed_at timestamptz, cutoff timestamptz
) RETURNS TABLE (starts_at timestamptz, ends_at timestamptz)
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
    WITH states AS (
        SELECT e.seq, e.recorded_at, (e.kind = 'held' AND e.reason = 'operator') AS waiting
        FROM public.portal_work_events e
        WHERE (e.request_id,e.client_id) = (project,workspace) AND e.authorization_id IS NULL
          AND e.kind IN ('held','ready','resumed','finished')
          AND isfinite(order_placed_at) AND isfinite(e.recorded_at)
          AND e.recorded_at >= order_placed_at AND e.recorded_at < least(cutoff,statement_timestamp())
    ), changes AS (
        SELECT *, lag(waiting,1,false) OVER (ORDER BY seq) AS previously_waiting
        FROM states
    ), intervals AS (
        SELECT waiting, recorded_at AS starts_at, lead(recorded_at) OVER (ORDER BY seq) AS ends_at
        FROM changes
        WHERE waiting <> previously_waiting
    )
    SELECT starts_at, ends_at FROM intervals
    WHERE waiting AND ends_at >= starts_at
$$;
REVOKE ALL ON FUNCTION public.portal_completed_operator_waits(text,text,timestamptz,timestamptz) FROM PUBLIC;

CREATE OR REPLACE FUNCTION public.portal_operator_wait_timing(
    workspace text, period_start timestamptz, period_end timestamptz,
    viewer_issuer text, viewer_subject text, viewer_incarnation uuid
) RETURNS TABLE (completed bigint, typical_minutes bigint)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
    SELECT count(*), floor(percentile_cont(0.5) WITHIN GROUP (
        ORDER BY extract(epoch FROM w.ends_at-w.starts_at)::double precision/60
    ))::bigint
    FROM public.portal_memberships m
    CROSS JOIN public.portal_orders o
    CROSS JOIN LATERAL public.portal_completed_operator_waits(o.request_id,o.client_id,o.placed_at,period_end) w
    WHERE (m.issuer,m.subject,m.incarnation) = (viewer_issuer,viewer_subject,viewer_incarnation)
      AND m.role = 'operator' AND NOT m.revoked
      AND isfinite(period_start) AND isfinite(period_end) AND period_start < period_end
      AND o.client_id = workspace AND w.ends_at >= period_start
    HAVING count(*) > 0
$$;

CREATE FUNCTION public.portal_operator_request_wait_minutes(
    order_id text, request_id text, workspace text,
    viewer_issuer text, viewer_subject text, viewer_incarnation uuid
) RETURNS bigint
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
    SELECT floor(sum(extract(epoch FROM w.ends_at-w.starts_at))/60)::bigint
    FROM public.portal_orders o
    JOIN public.portal_memberships viewer ON (viewer.issuer,viewer.subject,viewer.incarnation) =
        (viewer_issuer,viewer_subject,viewer_incarnation) AND viewer.role = 'operator' AND NOT viewer.revoked
    CROSS JOIN LATERAL public.portal_completed_operator_waits(o.request_id,o.client_id,o.placed_at,statement_timestamp()) w
    WHERE (o.id,o.request_id,o.client_id) = ($1,$2,$3)
$$;
REVOKE ALL ON FUNCTION public.portal_operator_request_wait_minutes(text,text,text,text,text,uuid) FROM PUBLIC;

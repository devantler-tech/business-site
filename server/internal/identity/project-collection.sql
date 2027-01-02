-- A NULL list is an earlier, default-branch-only receipt. An empty list means
-- the handover checked for work and included no additional revisions.
ALTER TABLE public.portal_code_downloads
    ADD COLUMN work_revisions text[],
    ADD COLUMN work_omitted boolean,
    ADD CONSTRAINT portal_work_receipt CHECK (
        (work_revisions IS NULL) = (work_omitted IS NULL)
        AND array_position(work_revisions,NULL) IS NULL
        AND array_to_string(work_revisions,',') ~ '^([0-9a-f]{40}(,[0-9a-f]{40})*)?$'
    );

-- The web role cannot read work events. Give a member only the numbers
-- reported for this project's paid work, never notes or free-form links.
-- One project has a few rows. Compiling the query first took most of a second.
CREATE FUNCTION public.portal_project_collection(
    project text, workspace text, viewer_issuer text, viewer_subject text, viewer_incarnation uuid, reviewing boolean
) RETURNS TABLE (repository text, collect_from timestamptz, state text, paid text[], pulls integer[])
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp SET jit=off AS $$
WITH stopped AS (
    -- Card orders renew at midnight UTC, so their hosting ends then too.
    SELECT o.id, o.one_time_minor, o.early_start_at, w.withdrawn_at, s.owed_minor,
        h.outcome='complete' AND w.order_id IS NULL AS delivered,
        greatest(h.verified_at,q.closed_at,w.withdrawn_at,c.completed_at,
            e.ends_at) AS since,
        public.portal_work_repository(project,workspace) AS target
    FROM public.portal_orders o
    LEFT JOIN public.portal_project_handoffs h ON (h.request_id,h.client_id)=(o.request_id,o.client_id)
    LEFT JOIN public.portal_request_closures q ON (q.request_id,q.client_id)=(o.request_id,o.client_id)
    LEFT JOIN public.portal_order_withdrawals w ON w.order_id=o.id
    LEFT JOIN public.portal_withdrawal_settlements s ON s.order_id=o.id
    LEFT JOIN public.portal_order_completions c ON c.order_id=o.id
    -- A customer can end hosting before the month the operator gave.
    LEFT JOIN (SELECT r.order_id,(coalesce(x.last_month,r.last_month)+interval '1 month') AT TIME ZONE
                   (CASE WHEN b.collection='card' OR b.company_test_checkout THEN 'UTC' ELSE 'Europe/Copenhagen' END) AS ends_at
               FROM public.portal_order_ends r JOIN public.portal_orders b ON b.id=r.order_id
               LEFT JOIN public.portal_earlier_order_ends x ON x.order_id=r.order_id) e ON e.order_id=o.id
    WHERE (o.request_id,o.client_id)=(project,workspace) AND o.appointment_reservation_id IS NULL
      AND (h.verified_at IS NOT NULL OR q.closed_at IS NOT NULL OR w.withdrawn_at IS NOT NULL
           OR c.completed_at IS NOT NULL OR e.ends_at<=statement_timestamp())
      AND NOT EXISTS (SELECT 1 FROM public.portal_workspace_settings x WHERE x.workspace_id=workspace AND x.closed_at IS NOT NULL)
      AND EXISTS (
          SELECT 1 FROM public.portal_memberships m
          WHERE (m.issuer,m.subject,m.incarnation)=(viewer_issuer,viewer_subject,viewer_incarnation)
            AND NOT m.revoked AND ((reviewing AND m.role='operator')
              OR (NOT reviewing AND m.role='client' AND m.client_id=workspace))
      )
), paid_work AS (
    -- This is evidence of money kept for work already made. It never
    -- authorizes more work. A partial return need not erase that evidence.
    -- A withdrawal without an early start owes nothing, even before the refund.
    SELECT project AS item
    FROM stopped o JOIN public.portal_order_charges c ON c.order_id=o.id AND c.period='acceptance'
    WHERE c.state='settled' AND c.gross_minor=o.one_time_minor AND c.settled_at<=statement_timestamp()
      AND (o.withdrawn_at IS NULL OR (o.early_start_at IS NOT NULL AND c.settled_at<=o.withdrawn_at AND coalesce(o.owed_minor,c.gross_minor)>0))
      AND NOT EXISTS (SELECT 1 FROM public.portal_charge_reversals r
          WHERE (r.order_id,r.period)=(c.order_id,c.period) AND
             (r.reason='disputed' OR c.gross_minor<=coalesce(
                (SELECT f.amount_minor FROM public.portal_card_refund_observations f
                 WHERE (f.order_id,f.reference)=(c.order_id,c.provider_ref) ORDER BY f.seq DESC LIMIT 1),
                (SELECT max(m.amount_minor) FROM public.portal_card_money m
                 WHERE (m.order_id,m.reference,m.kind)=(c.order_id,c.provider_ref,'returned')),c.gross_minor)))
    UNION
    -- A feature may have been paid by a different order in the workspace.
    -- Use its actual lease, never the workspace's current subscription.
    SELECT f.id FROM stopped o
    JOIN public.portal_requests f ON (f.project_order_id,f.client_id)=(o.id,workspace)
    JOIN public.portal_work_leases l ON (l.request_id,l.client_id,l.repository)=(f.id,workspace,o.target)
    JOIN public.portal_orders sponsor ON (sponsor.id,sponsor.client_id)=(l.order_id,workspace)
    JOIN public.portal_order_charges c ON (c.order_id,c.period)=(l.order_id,l.charge_period)
    WHERE l.class='pace' AND c.state='settled' AND c.settled_at<=statement_timestamp()
      AND NOT EXISTS (SELECT 1 FROM public.portal_charge_reversals r WHERE (r.order_id,r.period)=(c.order_id,c.period))
      AND NOT EXISTS (SELECT 1 FROM public.portal_order_withdrawals w WHERE w.order_id=sponsor.id)
), collection AS (
    SELECT o.target,o.since,ARRAY(SELECT item FROM paid_work ORDER BY item) AS items,
        CASE
        WHEN NOT coalesce(o.delivered,false) AND NOT EXISTS (SELECT 1 FROM paid_work) THEN 'pending'
        WHEN o.target IS NULL THEN 'missing-repository'
        -- Another customer's project keeps the repository back while it has it, and for good
        -- once work was done for it there. A corrected mistake alone doesn't. The customer's
        -- own projects can share it: hosting that moves to a new order keeps its repository.
        WHEN EXISTS (SELECT 1 FROM public.portal_work_targets t WHERE t.repository=o.target
                     AND t.client_id<>workspace
                     AND (public.portal_work_repository(t.request_id,t.client_id)=o.target
                       OR EXISTS (SELECT 1 FROM public.portal_work_leases l WHERE l.repository=o.target
                                  AND l.client_id=t.client_id))) THEN 'unavailable'
        WHEN NOT EXISTS (SELECT 1 FROM public.portal_memberships m
                        WHERE m.role='client' AND m.client_id=workspace AND NOT m.revoked) THEN 'unavailable'
        ELSE coalesce((SELECT CASE WHEN d.work_omitted THEN 'omitted' ELSE 'collected' END
                       FROM public.portal_code_downloads d
                       WHERE (d.request_id,d.client_id,d.repository)=(project,workspace,o.target)
                         AND d.downloaded_at>=o.since AND d.work_revisions IS NOT NULL
                       ORDER BY d.downloaded_at DESC,d.id DESC LIMIT 1),'ready') END AS result
    FROM stopped o
)
SELECT CASE WHEN NOT reviewing AND a.result IN ('ready','omitted','collected') THEN a.target END,
    a.since,a.result,a.items,
    ARRAY(SELECT DISTINCT split_part(e.reference,'/',7)::integer AS number
          FROM public.portal_work_events e
          WHERE NOT reviewing AND e.client_id=workspace AND e.request_id=ANY(a.items)
            AND e.kind='ready' AND e.fence IS NOT NULL
            AND starts_with(e.reference,'https://github.com/'||a.target||'/pull/')
            AND split_part(e.reference,'/',7) ~ '^[1-9][0-9]{0,8}$'
            AND e.reference='https://github.com/'||a.target||'/pull/'||split_part(e.reference,'/',7)
          ORDER BY number)
FROM collection a
$$;
REVOKE ALL ON FUNCTION public.portal_project_collection(text,text,text,text,uuid,boolean) FROM PUBLIC;

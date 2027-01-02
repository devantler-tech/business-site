CREATE TABLE public.portal_application_details (
    request_id text NOT NULL,
    client_id text NOT NULL CHECK (client_id = 'devantler-tech'),
    title text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 120),
    brief text NOT NULL CHECK (char_length(brief) BETWEEN 1 AND 1200),
    PRIMARY KEY (request_id,client_id),
    FOREIGN KEY (request_id,client_id) REFERENCES public.portal_requests(id,client_id) ON DELETE CASCADE
);
REVOKE ALL ON public.portal_application_details FROM PUBLIC;

-- Refresh the display record only after verifying the original registration and
-- the same repository. The caller holds the project lock and rechecks its flag
-- before committing. The request, accepted offer and order remain evidence.
CREATE FUNCTION public.portal_refresh_application_details(
    project text, actor_issuer text, actor_subject text, actor_incarnation uuid,
    request_key text, offer_key text, share_key text, takeover_key text,
    source_repository text, product_kind text, new_title text, new_brief text
) RETURNS void
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
    INSERT INTO public.portal_application_details AS saved (request_id,client_id,title,brief)
    SELECT q.id,q.client_id,new_title,new_brief
    FROM public.portal_requests q
    JOIN public.portal_orders o ON (o.request_id,o.client_id)=(q.id,q.client_id)
    JOIN public.portal_project_handoffs h ON (h.request_id,h.client_id)=(q.id,q.client_id)
    JOIN public.portal_work_events e ON e.seq=h.finished_event
    JOIN public.portal_work_targets t ON (t.request_id,t.client_id)=(q.id,q.client_id)
    WHERE (q.id,q.client_id,q.submission_key,q.product)=(project,'devantler-tech',request_key,product_kind)
      AND q.started_by_operator AND q.project_order_id IS NULL
      AND o.collection='internal' AND NOT o.company_test_checkout
      AND h.ready_event IS NULL AND h.outcome='complete' AND e.submission_key=takeover_key
      AND t.repository=source_repository
      AND NOT EXISTS (SELECT 1 FROM public.portal_work_targets w
        WHERE (w.request_id,w.client_id)=(q.id,q.client_id) AND w.seq<>t.seq)
      AND NOT EXISTS (SELECT 1 FROM public.portal_proposals p
        WHERE (p.request_id,p.client_id)=(q.id,q.client_id) AND p.submission_key<>offer_key)
      AND NOT EXISTS (SELECT 1 FROM public.portal_proposal_visibility v
        WHERE (v.request_id,v.client_id)=(q.id,q.client_id) AND v.submission_key<>share_key)
      AND NOT EXISTS (SELECT 1 FROM public.portal_request_revisions r WHERE (r.request_id,r.client_id)=(q.id,q.client_id))
      AND NOT EXISTS (SELECT 1 FROM public.portal_request_closures c WHERE (c.request_id,c.client_id)=(q.id,q.client_id))
      AND NOT EXISTS (SELECT 1 FROM public.portal_order_withdrawals w WHERE w.order_id=o.id)
      AND NOT EXISTS (SELECT 1 FROM public.portal_order_ends x WHERE x.order_id=o.id)
      AND NOT EXISTS (SELECT 1 FROM public.portal_workspace_settings s WHERE s.workspace_id=q.client_id AND s.closed_at IS NOT NULL)
      AND EXISTS (SELECT 1 FROM public.portal_memberships m
        WHERE (m.issuer,m.subject,m.incarnation,m.client_id,m.role)=(actor_issuer,actor_subject,actor_incarnation,q.client_id,'operator')
          AND NOT m.revoked)
      AND ((q.title,q.brief) IS DISTINCT FROM (new_title,new_brief) OR EXISTS (
        SELECT 1 FROM public.portal_application_details a WHERE (a.request_id,a.client_id)=(q.id,q.client_id)))
    ON CONFLICT (request_id,client_id) DO UPDATE SET title=excluded.title,brief=excluded.brief
      WHERE (saved.title,saved.brief) IS DISTINCT FROM (excluded.title,excluded.brief)
$$;
REVOKE ALL ON FUNCTION public.portal_refresh_application_details(text,text,text,uuid,text,text,text,text,text,text,text,text) FROM PUBLIC;

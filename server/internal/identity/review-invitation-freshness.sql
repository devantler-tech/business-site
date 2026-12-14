CREATE OR REPLACE FUNCTION public.portal_review_invitation_pending(candidate public.portal_review_invitation_queue)
RETURNS boolean LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
    SELECT candidate.attempt_started_at IS NULL AND candidate.attempt_count < 3
      AND candidate.retry_at <= clock_timestamp()
      -- Elapsed hours keep the dispatch window consistent across clock changes.
      AND candidate.verified_at > clock_timestamp() - interval '24 hours'
      AND candidate.verified_at <= clock_timestamp()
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

CREATE OR REPLACE FUNCTION public.portal_review_invitation_pending(candidate public.portal_review_invitation_queue)
RETURNS boolean LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
    SELECT candidate.attempt_started_at IS NULL AND candidate.attempt_count < 3
      AND candidate.retry_at <= dispatch.checked_at
      -- Elapsed hours keep the dispatch window consistent across clock changes.
      AND candidate.verified_at > dispatch.checked_at - interval '24 hours'
      AND candidate.verified_at <= dispatch.checked_at
      AND EXISTS (
          SELECT 1 FROM public.portal_orders AS orders
          JOIN public.portal_project_handoffs AS handoff USING (request_id, client_id)
          WHERE handoff.finished_event = candidate.handoff_event
            AND handoff.verified_at = candidate.verified_at
            AND orders.client_issuer = candidate.issuer AND orders.client_subject = candidate.subject
            AND orders.collection IN ('invoice', 'card')
            AND orders.client_id NOT IN ('devantler-tech', 'preview-demo')
      )
      AND NOT EXISTS (
          SELECT 1 FROM public.portal_customer_deletions AS deletion
          WHERE (deletion.issuer, deletion.subject) = (candidate.issuer, candidate.subject)
          UNION ALL
          SELECT 1 FROM public.portal_review_invitation_opt_outs AS objection
          WHERE (objection.issuer, objection.subject) = (candidate.issuer, candidate.subject)
          UNION ALL
          SELECT 1 FROM public.portal_memberships AS membership
          WHERE (membership.issuer, membership.subject) = (candidate.issuer, candidate.subject)
            AND membership.role = 'operator'
      )
    FROM (SELECT clock_timestamp() AS checked_at) AS dispatch
$$;

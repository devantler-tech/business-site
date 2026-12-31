-- A finished build is not the end of hosting. Collection dates, funds and
-- repository access must never be calculated from this directory entry.
CREATE TABLE public.portal_project_archives (
    request_id text PRIMARY KEY,
    client_id text NOT NULL,
    operator_issuer text NOT NULL,
    operator_subject text NOT NULL,
    closed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    FOREIGN KEY(request_id,client_id) REFERENCES public.portal_requests(id,client_id) ON DELETE CASCADE
);
REVOKE ALL ON public.portal_project_archives FROM PUBLIC;

-- A credit note or an abandoned draft is not a payment. Keep the provider's
-- decision separate from funding, including a confirmed sandbox cancellation.
ALTER TABLE public.portal_order_charges ADD COLUMN void_at timestamptz;
ALTER TABLE public.portal_company_stripe_checkouts ADD COLUMN cancel_at timestamptz;

-- A rolling older web process checks the exact writable checkout columns.
-- Keep those grants. Accept only an earlier end on a stopped test order.
CREATE FUNCTION public.portal_confirm_company_end(purchase text, subscription text, confirmed timestamptz)
RETURNS void LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
 UPDATE public.portal_company_stripe_checkouts k SET cancel_at=confirmed
 FROM public.portal_orders o
 WHERE o.id=purchase AND o.company_test_checkout AND k.order_id=o.id
   AND k.subscription_id=subscription AND (k.cancel_at IS NULL OR k.cancel_at>confirmed)
   AND (EXISTS (SELECT 1 FROM public.portal_order_ends e WHERE e.order_id=o.id)
     OR EXISTS (SELECT 1 FROM public.portal_order_withdrawals w WHERE w.order_id=o.id))
$$;
REVOKE ALL ON FUNCTION public.portal_confirm_company_end(text,text,timestamptz) FROM PUBLIC;

-- The browser checks the original durable session before and after the
-- mutation. Hold its exact operator membership for the rest of the transaction.
CREATE FUNCTION public.portal_cleanup_operator(who text, person text, epoch uuid)
RETURNS boolean LANGUAGE sql VOLATILE SET search_path=pg_catalog,pg_temp AS $$
 SELECT EXISTS (SELECT 1 FROM public.portal_memberships m
    WHERE (m.issuer,m.subject,m.incarnation,m.role)=(who,person,epoch,'operator')
    AND NOT m.revoked FOR SHARE)
$$;
REVOKE ALL ON FUNCTION public.portal_cleanup_operator(text,text,uuid) FROM PUBLIC;

CREATE FUNCTION public.portal_project_close_reason(item text)
RETURNS text LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
 SELECT coalesce((SELECT CASE
   WHEN EXISTS (SELECT 1 FROM public.portal_work_leases l JOIN public.portal_requests f ON f.id=l.request_id
     WHERE (f.id=q.id OR f.project_order_id=o.id) AND l.released_at IS NULL AND l.expires_at>clock_timestamp()) THEN 'agent'
   WHEN EXISTS (SELECT 1 FROM public.portal_project_feedback f WHERE f.request_id=q.id AND f.outcome<>'works'
     AND NOT EXISTS (SELECT 1 FROM public.portal_feedback_follow_ups u WHERE u.request_id=q.id)) THEN 'work'
   WHEN o.id IS NULL THEN ''
   WHEN EXISTS (SELECT 1 FROM public.portal_order_charges c WHERE c.order_id=o.id AND c.state<>'settled'
       AND c.void_at IS NULL AND (w.order_id IS NULL OR c.provider_ref IS NOT NULL))
     OR EXISTS (SELECT 1 FROM public.portal_card_checkouts k WHERE k.order_id=o.id AND k.state IN ('open','processing'))
     OR EXISTS (SELECT 1 FROM public.portal_company_stripe_checkouts k WHERE k.order_id=o.id AND
       (k.state IN ('open','processing') AND k.subscription_id IS NULL
        OR k.subscription_id IS NOT NULL AND (k.cancel_at IS NULL OR k.cancel_at > greatest(clock_timestamp(),
          CASE WHEN w.order_id IS NULL THEN (e.last_month+interval '1 month') AT TIME ZONE 'UTC' END))))
     OR EXISTS (SELECT 1 FROM public.portal_company_stripe_checkout_intents i WHERE i.order_id=o.id
       AND NOT EXISTS (SELECT 1 FROM public.portal_company_stripe_checkouts k
         WHERE (k.order_id,k.purpose,k.attempt)=(i.order_id,i.purpose,i.attempt)))
     OR EXISTS (SELECT 1 FROM public.portal_card_checkout_preparations p WHERE p.order_id=o.id AND p.reserved_until>clock_timestamp())
     OR EXISTS (SELECT 1 FROM public.portal_card_checkouts k WHERE k.order_id=o.id AND k.subscription_id IS NOT NULL
       AND k.subscription_ended_at IS NULL
       AND CASE WHEN w.order_id IS NULL THEN
         NOT EXISTS (SELECT 1 FROM effective_cancellations a WHERE a.subscription_id=k.subscription_id)
       ELSE NOT EXISTS (SELECT 1 FROM public.portal_withdrawal_cancellations a WHERE a.subscription_id=k.subscription_id) END)
     THEN 'payment'
   WHEN w.order_id IS NULL AND o.monthly_minor>0 AND e.order_id IS NULL THEN 'hosting'
   WHEN w.order_id IS NULL AND NOT EXISTS (SELECT 1 FROM public.portal_order_completions x WHERE x.order_id=o.id)
     AND NOT EXISTS (SELECT 1 FROM public.portal_project_handoffs h WHERE h.request_id=q.id) THEN 'work'
   WHEN EXISTS (SELECT 1 FROM public.portal_requests f WHERE f.project_order_id=o.id
     AND NOT EXISTS (SELECT 1 FROM public.portal_request_closures c WHERE c.request_id=f.id)
     -- The retention pass may not yet have recorded an automatic cancellation.
     AND NOT EXISTS (SELECT 1 FROM (WITH project_hosting SELECT * FROM hosting) h
       WHERE h.order_id=o.id AND h.ends_at<=clock_timestamp()
         AND NOT EXISTS (SELECT 1 FROM public.portal_work_leases l WHERE l.request_id=f.id AND l.class='pace'))
     AND NOT EXISTS (SELECT 1 FROM public.portal_delivery_history() d WHERE d.request_id=f.id AND d.task IS NULL AND d.state='finished'))
     THEN 'work'
   ELSE '' END
 FROM public.portal_requests q
 LEFT JOIN public.portal_orders o ON o.request_id=q.id
 LEFT JOIN public.portal_order_withdrawals w ON w.order_id=o.id
 LEFT JOIN effective_ends e ON e.order_id=o.id
 WHERE q.id=item AND q.project_order_id IS NULL),'missing')
$$;
REVOKE ALL ON FUNCTION public.portal_project_close_reason(text) FROM PUBLIC;

CREATE FUNCTION public.portal_archive_project(item text, who text, person text, epoch uuid, reopen boolean)
RETURNS text LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    workspace text;
    ordered boolean;
    archived boolean;
    reason text;
BEGIN
    IF reopen IS NULL THEN RETURN 'missing'; END IF;
    PERFORM pg_advisory_xact_lock(1869820518,hashtext(item));
    SELECT client_id INTO workspace FROM public.portal_requests
      WHERE id=item AND project_order_id IS NULL FOR UPDATE;
    IF NOT FOUND OR NOT public.portal_cleanup_operator(who,person,epoch) THEN RETURN 'missing'; END IF;
    IF EXISTS (SELECT 1 FROM public.portal_request_closures WHERE request_id=item AND client_subject IS NOT NULL)
      THEN RETURN 'cancelled'; END IF;
    SELECT EXISTS (SELECT 1 FROM public.portal_orders WHERE request_id=item) INTO ordered;
    SELECT EXISTS (SELECT 1 FROM public.portal_project_archives WHERE request_id=item) INTO archived;
    IF reopen THEN
      -- A cancellation or a paid project's separate build receipt stays put.
      IF NOT ordered THEN
        DELETE FROM public.portal_request_closures WHERE request_id=item AND operator_subject IS NOT NULL;
        IF NOT FOUND AND NOT archived THEN RETURN 'changed'; END IF;
      ELSIF NOT archived THEN RETURN 'changed';
      END IF;
      DELETE FROM public.portal_project_archives WHERE request_id=item;
    ELSE
      IF archived THEN RETURN 'changed'; END IF;
      PERFORM 1 FROM public.portal_work_lease_slot WHERE singleton FOR UPDATE;
      reason := public.portal_project_close_reason(item);
      IF reason<>'' THEN RETURN reason; END IF;
      INSERT INTO public.portal_project_archives(request_id,client_id,operator_issuer,operator_subject)
        VALUES(item,workspace,who,person);
      IF NOT ordered THEN
        INSERT INTO public.portal_request_closures(request_id,client_id,operator_issuer,operator_subject)
          VALUES(item,workspace,who,person) ON CONFLICT(request_id) DO NOTHING;
      END IF;
    END IF;
    INSERT INTO public.portal_operator_audit(actor_issuer,actor_subject,actor_kind,action,target,outcome)
      VALUES(who,person,'operator',CASE WHEN reopen THEN 'projects.reopen' ELSE 'projects.close' END,item,'allowed');
    RETURN CASE WHEN reopen THEN 'reopened' ELSE 'closed' END;
END $$;
REVOKE ALL ON FUNCTION public.portal_archive_project(text,text,text,uuid,boolean) FROM PUBLIC;

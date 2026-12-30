-- cspell:words cntrl
-- A review is an event on the customer's existing request. A favorable
-- review is a note, never a resume. A stop uses the same held event as a worker.
ALTER TABLE public.portal_work_events
  ADD COLUMN reviewer text CHECK (reviewer ~ '^[0-9a-f]{64}$'),
  ADD COLUMN reviewed_revision integer CHECK (reviewed_revision>=0),
  ADD COLUMN reviewed_acceptance text,
  ADD COLUMN reviewed_class text CHECK (reviewed_class IN ('fix','feature')),
  ADD COLUMN failed boolean NOT NULL DEFAULT false CHECK (NOT failed OR
    (fence IS NOT NULL AND (kind='paused' OR (kind='held' AND reason='doubt')))),
  ADD COLUMN customer_reply text CHECK (char_length(customer_reply) BETWEEN 1 AND 300 AND customer_reply ~ '[^[:space:]]'),
  ADD CONSTRAINT portal_review_fields CHECK (
    num_nonnulls(reviewer,reviewed_revision,reviewed_acceptance,reviewed_class)=CASE WHEN reviewer IS NULL THEN 0 ELSE 4 END
    AND (reviewer IS NULL OR (authorization_id IS NULL AND kind IN ('note','held')
      AND note IS NOT NULL AND char_length(note)<=300 AND reason IS DISTINCT FROM 'customer' AND reason IS DISTINCT FROM 'operator'))
    AND (customer_reply IS NULL OR (kind='note' AND operator_issuer IS NOT NULL))),
  DROP CONSTRAINT portal_work_event_actor,
  ADD CONSTRAINT portal_work_event_actor CHECK (
    num_nonnulls(fence,reviewer,operator_issuer)=1 AND (operator_issuer IS NULL)=(operator_subject IS NULL)),
  DROP CONSTRAINT portal_work_events_reason_check,
  ADD CONSTRAINT portal_work_events_reason_check CHECK (
    reason IN ('customer','operator','legal','technology','hosting-price','unsupported','money','security','irreversible','doubt'));
CREATE UNIQUE INDEX portal_one_request_review ON public.portal_work_events(request_id,reviewed_revision)
  WHERE reviewer IS NOT NULL;

-- Only an existing project with recorded software terms can be assessed.
-- Never treat a customer label or an agent's explanation as coverage.
CREATE FUNCTION public.portal_review_agreement(item text, workspace text)
RETURNS TABLE(agreement text, project text, scope text, deliverables text)
LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
SELECT a.id,o.request_id,p.scope,p.deliverables
FROM public.portal_requests f
JOIN public.portal_orders o ON (o.id,o.client_id)=(f.project_order_id,f.client_id)
JOIN public.portal_proposal_acceptances a ON (a.id,a.request_id,a.client_id)=(o.acceptance_id,o.request_id,o.client_id)
JOIN public.portal_proposals p ON (p.request_id,p.client_id,p.version,p.content_sha256)=
  (a.request_id,a.client_id,a.proposal_version,a.content_hash)
JOIN public.portal_proposal_visibility v ON (v.request_id,v.client_id,v.event,v.proposal_version,v.content_hash)=
  (a.request_id,a.client_id,a.visibility_event,p.version,p.content_sha256)
JOIN public.portal_memberships m ON (m.incarnation,m.client_id,m.role)=(a.client_incarnation,f.client_id,'client') AND NOT m.revoked
JOIN public.portal_memberships h ON (h.incarnation,h.client_id,h.role)=(v.operator_incarnation,v.operator_client,'operator') AND NOT h.revoked
WHERE (f.id,f.client_id)=(item,workspace) AND o.service_content_format=2 AND p.service_kind='software' AND v.action='share'
  AND o.monthly_minor>0 AND NOT EXISTS (SELECT 1 FROM public.portal_order_withdrawals w WHERE w.order_id=o.id)
  AND NOT EXISTS (SELECT 1 FROM public.portal_proposal_visibility n WHERE n.request_id=o.request_id AND n.event>v.event)
  AND NOT EXISTS (SELECT 1 FROM public.portal_request_closures c WHERE c.request_id=o.request_id AND c.client_subject IS NOT NULL)
  AND NOT EXISTS (SELECT 1 FROM public.portal_charge_reversals r WHERE r.order_id=o.id AND r.period='acceptance')
  AND public.portal_pace_hosting_clear(item,workspace)
  AND public.portal_work_item_open('pace',item,workspace,NULL)
$$;
REVOKE ALL ON FUNCTION public.portal_review_agreement(text,text) FROM PUBLIC;

-- Selection discloses just one item. The digest includes the exact text,
-- agreement, last event and authenticated reviewer. Re-reading is harmless.
CREATE FUNCTION public.portal_next_work_review(actor text)
RETURNS TABLE(token text, language text, title text, brief text, scope text, deliverables text,
  item text, workspace text, agreement text, revision integer, seen bigint)
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
WITH pending AS (
  SELECT coalesce(f.language,''),coalesce(r.title,f.title),coalesce(r.brief,f.brief),a.scope,a.deliverables,
    f.id,f.client_id,a.agreement,coalesce(r.revision,0),public.portal_work_latest_event(f.id,f.client_id,NULL)
  FROM public.portal_requests f
  CROSS JOIN LATERAL public.portal_review_agreement(f.id,f.client_id) a
  LEFT JOIN LATERAL (SELECT v.revision,v.title,v.brief FROM public.portal_request_revisions v
    WHERE (v.request_id,v.client_id)=(f.id,f.client_id) ORDER BY v.revision DESC LIMIT 1) r ON true
  WHERE actor ~ '^[0-9a-f]{64}$' AND f.project_order_id IS NOT NULL
    AND NOT EXISTS (SELECT 1 FROM public.portal_work_events e WHERE e.request_id=f.id AND e.reviewed_revision=coalesce(r.revision,0))
    AND NOT EXISTS (SELECT 1 FROM public.portal_work_leases l WHERE l.request_id=f.id
      AND (l.actor_key=actor OR clock_timestamp()<coalesce(l.released_at,l.expires_at)))
  ORDER BY f.submitted_at,f.id COLLATE "C" LIMIT 1
)
SELECT encode(sha256(convert_to(json_build_array(actor,pending)::text,'UTF8')),'hex'),pending.* FROM pending
$$;
REVOKE ALL ON FUNCTION public.portal_next_work_review(text) FROM PUBLIC;

CREATE FUNCTION public.portal_record_work_review(
  actor text, token text, choice text, stop text, explanation text, event_key text
) RETURNS text LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
  selected record;
  fresh record;
BEGIN
  IF current_setting('transaction_isolation')<>'read committed' OR NOT coalesce(
    choice IN ('fix','feature') AND char_length(explanation) BETWEEN 1 AND 300
    AND explanation ~ '[^[:space:]]' AND explanation !~ '[[:cntrl:]]'
    AND (stop IS NULL OR stop IN ('unsupported','technology','money','legal','security','irreversible','doubt','hosting-price')),
    false) THEN RETURN 'conflict'; END IF;
  SELECT * INTO selected FROM public.portal_next_work_review(actor);
  IF NOT FOUND OR selected.token IS DISTINCT FROM token THEN RETURN 'changed'; END IF;
  PERFORM pg_advisory_xact_lock(1869820518,hashtext(selected.item));
  PERFORM public.portal_lock_work_slot(selected.item,selected.workspace,NULL,NULL);
  IF public.portal_work_latest_event(selected.item,selected.workspace,NULL) IS DISTINCT FROM selected.seen THEN RETURN 'changed'; END IF;
  SELECT * INTO fresh FROM public.portal_next_work_review(actor);
  IF NOT FOUND OR fresh.token IS DISTINCT FROM token THEN RETURN 'changed'; END IF;
  INSERT INTO public.portal_work_events(request_id,client_id,submission_key,kind,reason,note,
    reviewer,reviewed_class,reviewed_revision,reviewed_acceptance)
  VALUES(fresh.item,fresh.workspace,event_key,CASE WHEN stop IS NULL THEN 'note' ELSE 'held' END,
    stop,explanation,actor,choice,fresh.revision,fresh.agreement);
  RETURN 'recorded';
END;
$$;
REVOKE ALL ON FUNCTION public.portal_record_work_review(text,text,text,text,text,text) FROM PUBLIC;

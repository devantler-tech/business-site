-- A draft belongs to one open window. No draft grants work authority.
CREATE TABLE public.portal_question_drafts (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    fence bigint NOT NULL REFERENCES public.portal_work_leases(fence) ON DELETE CASCADE,
    worker text NOT NULL,
    submission_key public.portal_consent_key NOT NULL,
    decision_key public.portal_consent_key NOT NULL UNIQUE,
    seen bigint NOT NULL,
    request_hash public.portal_consent_hash NOT NULL,
    question text NOT NULL CHECK (char_length(question) BETWEEN 1 AND 500),
    UNIQUE(worker,submission_key)
);
CREATE TABLE public.portal_question_reviews (
    draft bigint PRIMARY KEY REFERENCES public.portal_question_drafts ON DELETE CASCADE,
    reviewer text NOT NULL,
    submission_key public.portal_consent_key NOT NULL,
    decision text NOT NULL CHECK (decision IN ('pass','rewrite','stop','limit')),
    reason text NOT NULL CHECK (reason IN ('','offer','promise','terms','approval','unsupported',
        'infrastructure','money','law','security','irreversible','doubt')),
    event bigint UNIQUE REFERENCES public.portal_work_events(seq) ON DELETE CASCADE,
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    UNIQUE(reviewer,submission_key),
    CHECK ((decision='rewrite')=(event IS NULL)),
    CHECK ((decision='stop')=(reason<>''))
);
CREATE TABLE public.portal_work_replies (
    question bigint PRIMARY KEY REFERENCES public.portal_question_reviews(event) ON DELETE CASCADE,
    event bigint NOT NULL UNIQUE REFERENCES public.portal_work_events(seq) ON DELETE CASCADE,
    incarnation uuid NOT NULL,
    maintainer boolean NOT NULL,
    answer text NOT NULL CHECK (char_length(answer)<=1000 AND (answer='')=maintainer)
);
REVOKE ALL ON public.portal_question_drafts,public.portal_question_reviews,public.portal_work_replies FROM PUBLIC;

-- A draft or a rewrite can change the next decision without a work event.
-- Advance the same revision as the lease guards, once at commit.
CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed
    AFTER INSERT OR UPDATE OR DELETE ON public.portal_question_drafts
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION public.portal_record_work_queue_revision();
CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed
    AFTER INSERT OR UPDATE OR DELETE ON public.portal_question_reviews
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION public.portal_record_work_queue_revision();
CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed
    AFTER INSERT OR UPDATE OR DELETE ON public.portal_work_replies
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION public.portal_record_work_queue_revision();

-- Only a pass publishes the original text. Even the operator list gets
-- just the reason for a stop. A rewrite produces no customer event at all.
CREATE FUNCTION public.portal_question_history()
RETURNS TABLE(request_id text,client_id text,class text,task text,event bigint,latest bigint,
    asked_at timestamptz,state text,question text,answer text,answered_at timestamptz,reason text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
    SELECT e.request_id,e.client_id,l.class,e.authorization_id::text,e.seq,h.latest,e.recorded_at,
        CASE WHEN r.maintainer=false THEN 'answered'
             WHEN h.latest<>coalesce(r.event,e.seq) OR (l.class='project' AND EXISTS (
                 SELECT 1 FROM public.portal_orders o JOIN public.portal_order_completions c ON c.order_id=o.id
                 WHERE (o.request_id,o.client_id)=(e.request_id,e.client_id))) THEN 'changed'
             WHEN r.maintainer THEN 'escalated'
             WHEN v.decision='pass' THEN 'waiting'
             WHEN v.decision='stop' THEN 'blocked' ELSE 'limit' END,
        CASE WHEN v.decision='pass' THEN d.question ELSE '' END,coalesce(r.answer,''),a.recorded_at,v.reason
    FROM public.portal_question_reviews v
    JOIN public.portal_question_drafts d ON d.id=v.draft
    JOIN public.portal_work_events e ON e.seq=v.event
    JOIN public.portal_work_leases l ON l.fence=e.fence
    CROSS JOIN LATERAL (SELECT public.portal_work_latest_event(e.request_id,e.client_id,e.authorization_id) AS latest) h
    LEFT JOIN public.portal_work_replies r ON r.question=e.seq
    LEFT JOIN public.portal_work_events a ON a.seq=r.event
$$;
REVOKE ALL ON FUNCTION public.portal_question_history() FROM PUBLIC;

-- The checked release helper uses the same slot, lease, event comparison,
-- original project approval, hosted fix or Pace funding and queue revision
-- as a ready release. A proposal only validates. A pass or stop releases.
CREATE FUNCTION public.portal_ask_work(worker_id text,held_fence bigint,ask_key text,seen_event bigint,
    prompt text,fingerprint text,observed_revision bigint,decision_token text)
RETURNS text LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    held public.portal_work_leases;
    saved record;
    status text;
    limited boolean;
    proposed bigint;
BEGIN
    SELECT l.* INTO held FROM public.portal_work_leases l WHERE (l.actor_key,l.fence)=(worker_id,held_fence);
    IF NOT FOUND THEN RETURN 'lost'; END IF;
    PERFORM public.portal_lock_work_slot(held.request_id,held.client_id,held.approval_id,held.authorization_id);
    SELECT d.fence,d.seen,d.question,d.request_hash,v.decision INTO saved
    FROM public.portal_question_drafts d LEFT JOIN public.portal_question_reviews v ON v.draft=d.id
    WHERE (d.worker,d.submission_key)=(worker_id,ask_key);
    IF FOUND THEN
        IF (saved.fence,saved.seen,saved.question) IS DISTINCT FROM (held_fence,seen_event,prompt) THEN RETURN 'changed'; END IF;
        IF saved.decision IS NULL THEN
            IF observed_revision IS NULL THEN RETURN 'lost'; END IF;
            IF saved.request_hash<>fingerprint THEN RETURN 'changed'; END IF;
            -- A pending retry still needs this fence's original authority.
            status := public.portal_release_work_checked(worker_id,held_fence,ask_key,seen_event,
                'operator','Question',NULL,observed_revision,true);
            IF status<>'recorded' THEN RETURN status; END IF;
        END IF;
        RETURN CASE saved.decision WHEN 'pass' THEN 'waiting' WHEN 'stop' THEN 'blocked'
            WHEN 'rewrite' THEN 'rewrite' WHEN 'limit' THEN 'limit' ELSE 'review' END;
    END IF;
    IF observed_revision IS NULL THEN RETURN 'lost'; END IF;
    IF EXISTS (SELECT 1 FROM public.portal_question_drafts d WHERE d.fence=held_fence AND d.seen=seen_event
        AND NOT EXISTS (SELECT 1 FROM public.portal_question_reviews v WHERE v.draft=d.id))
      OR EXISTS (SELECT 1 FROM public.portal_work_events e WHERE (e.request_id,e.submission_key)=(held.request_id,ask_key))
    THEN RETURN 'changed'; END IF;
    SELECT count(*)>=3 INTO limited FROM public.portal_question_reviews v JOIN public.portal_work_events e ON e.seq=v.event
        WHERE (e.request_id,e.client_id)=(held.request_id,held.client_id)
          AND e.authorization_id IS NOT DISTINCT FROM held.authorization_id AND v.decision='pass';
    status := public.portal_release_work_checked(worker_id,held_fence,ask_key,seen_event,'operator','Question',NULL,observed_revision,NOT limited);
    IF status<>'recorded' THEN RETURN status; END IF;
    INSERT INTO public.portal_question_drafts(fence,worker,submission_key,decision_key,seen,request_hash,question)
    VALUES(held_fence,worker_id,ask_key,decision_token,seen_event,fingerprint,prompt) RETURNING id INTO proposed;
    IF limited THEN
        INSERT INTO public.portal_question_reviews(draft,reviewer,submission_key,decision,reason,event)
        VALUES(proposed,'limit:'||worker_id,ask_key,'limit','',public.portal_work_latest_event(held.request_id,held.client_id,held.authorization_id));
        RETURN 'limit';
    END IF;
    RETURN 'review';
END;
$$;
REVOKE ALL ON FUNCTION public.portal_ask_work(text,bigint,text,bigint,text,text,bigint,text) FROM PUBLIC;

-- A single active window can have one proposal about the current event.
-- The reviewer cannot select a client, repository, task or earlier draft.
CREATE FUNCTION public.portal_pending_question(reader text)
RETURNS TABLE(id bigint,worker text,fence bigint,question text,request_hash text,decision_key text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
    SELECT d.id,d.worker,d.fence,d.question,d.request_hash::text,d.decision_key::text
    FROM public.portal_question_drafts d JOIN public.portal_work_leases l ON l.fence=d.fence
    WHERE d.worker<>reader AND l.actor_key=d.worker AND l.released_at IS NULL AND l.expires_at>clock_timestamp()
      AND public.portal_work_latest_event(l.request_id,l.client_id,l.authorization_id)=d.seen
      AND NOT EXISTS (SELECT 1 FROM public.portal_question_reviews v WHERE v.draft=d.id)
    ORDER BY d.id LIMIT 1
$$;
REVOKE ALL ON FUNCTION public.portal_pending_question(text) FROM PUBLIC;

CREATE FUNCTION public.portal_review_question(reader text,proposal bigint,review_key text,verdict text,
    why text,observed_revision bigint)
RETURNS TABLE(result text,event bigint)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    held public.portal_work_leases;
    d public.portal_question_drafts;
    v public.portal_question_reviews;
    destination text;
BEGIN
    SELECT * INTO d FROM public.portal_question_drafts WHERE id=proposal AND worker<>reader AND decision_key=review_key;
    IF NOT FOUND THEN RETURN QUERY SELECT 'lost',0::bigint; RETURN; END IF;
    SELECT l.* INTO STRICT held FROM public.portal_work_leases l WHERE l.fence=d.fence;
    PERFORM public.portal_lock_work_slot(held.request_id,held.client_id,held.approval_id,held.authorization_id);
    SELECT * INTO v FROM public.portal_question_reviews WHERE draft=proposal;
    IF FOUND THEN
        RETURN QUERY SELECT CASE WHEN (v.reviewer,v.submission_key,v.decision,v.reason)=(reader,review_key,verdict,why)
            THEN 'recorded' ELSE 'changed' END,0::bigint;
        RETURN;
    END IF;
    IF observed_revision IS NULL OR verdict IS NULL OR verdict NOT IN ('pass','rewrite','stop','inspect')
      OR NOT EXISTS (SELECT 1 FROM public.portal_pending_question(reader) p WHERE p.id=proposal)
      OR EXISTS (SELECT 1 FROM public.portal_question_reviews x WHERE (x.reviewer,x.submission_key)=(reader,review_key))
      OR EXISTS (SELECT 1 FROM public.portal_work_events x WHERE (x.request_id,x.submission_key)=(held.request_id,d.submission_key))
    THEN RETURN QUERY SELECT 'changed',0::bigint; RETURN; END IF;
    destination := CASE WHEN verdict='pass' THEN 'customer' ELSE 'operator' END;
    -- The reviewer's read uses the same checks as a decision. It cannot
    -- release the window, consume the key or record a review.
    result := public.portal_release_work_checked(d.worker,d.fence,d.submission_key,d.seen,
        destination,'Question',NULL,observed_revision,verdict IN ('rewrite','inspect'));
    IF result<>'recorded' OR verdict='inspect' THEN RETURN QUERY SELECT result,0::bigint; RETURN; END IF;
    IF verdict<>'rewrite' THEN
        SELECT e.seq INTO STRICT event FROM public.portal_work_events e
        WHERE (e.request_id,e.submission_key,e.fence,e.kind,e.reason)=(held.request_id,d.submission_key,d.fence,'held',destination)
          AND e.release_transaction=pg_current_xact_id();
    END IF;
    INSERT INTO public.portal_question_reviews(draft,reviewer,submission_key,decision,reason,event)
    VALUES(proposal,reader,review_key,verdict,why,event);
    event := coalesce(event,0);
    RETURN NEXT;
END;
$$;
REVOKE ALL ON FUNCTION public.portal_review_question(text,bigint,text,text,text,bigint) FROM PUBLIC;

CREATE FUNCTION public.portal_answer_question(project text,workspace text,actor_issuer text,actor_subject text,
    actor_incarnation uuid,seen bigint,event_key text,human boolean,reply text)
RETURNS text LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    hold public.portal_work_events;
    response bigint;
BEGIN
    IF current_setting('transaction_isolation')<>'read committed' OR
       NOT coalesce((human AND reply='') OR (NOT human AND btrim(reply)<>'' AND char_length(reply)<=1000),false)
    THEN RETURN 'conflict'; END IF;
    PERFORM 1 FROM public.portal_memberships m
      WHERE m.incarnation=actor_incarnation AND NOT m.revoked AND m.role='client' AND m.client_id=workspace
        AND (m.issuer,m.subject)=(actor_issuer,actor_subject) FOR SHARE;
    IF NOT FOUND THEN RETURN 'denied'; END IF;
    SELECT e.* INTO hold FROM public.portal_work_events e JOIN public.portal_question_reviews p ON p.event=e.seq
      WHERE (e.request_id,e.client_id,e.seq,e.kind,e.reason,p.decision)=(project,workspace,seen,'held','customer','pass');
    IF NOT FOUND THEN RETURN 'missing'; END IF;
    PERFORM public.portal_lock_work_slot(project,workspace,NULL,hold.authorization_id);
    IF public.portal_work_latest_event(project,workspace,hold.authorization_id) IS DISTINCT FROM seen
      OR EXISTS (SELECT 1 FROM public.portal_work_leases l JOIN public.portal_orders o
           ON (o.request_id,o.client_id)=(l.request_id,l.client_id) JOIN public.portal_order_completions c ON c.order_id=o.id
           WHERE l.fence=hold.fence AND l.class='project')
      OR EXISTS (SELECT 1 FROM public.portal_workspace_settings s WHERE s.workspace_id=workspace AND s.closed_at IS NOT NULL)
      OR EXISTS (SELECT 1 FROM public.portal_request_closures c WHERE c.request_id=project
          AND (c.client_subject IS NOT NULL OR hold.authorization_id IS NULL))
      OR EXISTS (SELECT 1 FROM public.portal_orders o JOIN public.portal_order_withdrawals v ON v.order_id=o.id
          WHERE o.client_id=workspace AND (o.request_id=project OR o.id=(SELECT q.project_order_id FROM public.portal_requests q WHERE q.id=project)))
    THEN RETURN 'outdated'; END IF;
    -- The answer never becomes a note or an operator instruction. A request
    -- for a person leaves an operator hold that only the operator can lift.
    IF public.portal_record_work_event(project,hold.authorization_id,'urn:portal:question',actor_incarnation::text,
        NULL,seen,event_key,CASE WHEN human THEN 'held' ELSE 'resumed' END,CASE WHEN human THEN 'operator' END,
        NULL,workspace) IS DISTINCT FROM 'recorded' THEN RETURN 'outdated'; END IF;
    response := public.portal_work_latest_event(project,workspace,hold.authorization_id);
    INSERT INTO public.portal_work_replies(question,event,incarnation,maintainer,answer)
    VALUES(seen,response,actor_incarnation,human,reply);
    RETURN 'recorded';
END;
$$;
REVOKE ALL ON FUNCTION public.portal_answer_question(text,text,text,text,uuid,bigint,text,boolean,text) FROM PUBLIC;

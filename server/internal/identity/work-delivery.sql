-- An attempt describes exactly one checked release. Never promote an earlier
-- "ready" claim, even on a retry after the switch has been turned on.
-- Writes in a PL/pgSQL exception block can have a different transaction ID.
-- Stamp the top-level transaction instead. Existing events keep NULL.
ALTER TABLE public.portal_work_events ADD COLUMN release_transaction xid8;
ALTER TABLE public.portal_work_events ALTER COLUMN release_transaction SET DEFAULT pg_current_xact_id();

CREATE TABLE public.portal_delivery_checks (
    ready_event bigint PRIMARY KEY REFERENCES public.portal_work_events(seq) ON DELETE CASCADE,
    result_event bigint NOT NULL UNIQUE REFERENCES public.portal_work_events(seq) ON DELETE CASCADE,
    proof_hash public.portal_consent_hash NOT NULL,
    reason text NOT NULL CHECK (reason IN ('','missing','unreadable','mismatch','stale','checks','review','deployment','acceptance','website')),
    head text NOT NULL,
    reviewer text NOT NULL,
    signer text NOT NULL,
    url text NOT NULL,
    page_hash text NOT NULL,
    summary_en text NOT NULL,
    summary_da text NOT NULL,
    CHECK (reason<>'' OR (head ~ '^[0-9a-f]{40}$' AND reviewer ~ '^[0-9a-f]{64}$'
        AND signer ~ '^[0-9a-f]{64}$' AND page_hash ~ '^[0-9a-f]{64}$'
        AND starts_with(url,'https://') AND char_length(url)<=2048
        AND char_length(summary_en) BETWEEN 1 AND 180 AND char_length(summary_da) BETWEEN 1 AND 180))
);
CREATE TABLE public.portal_delivery_answers (
    ready_event bigint PRIMARY KEY REFERENCES public.portal_delivery_checks ON DELETE CASCADE,
    answer_event bigint UNIQUE NOT NULL REFERENCES public.portal_work_events(seq) ON DELETE CASCADE,
    incarnation uuid NOT NULL,
    confirmed boolean NOT NULL,
    details text NOT NULL CHECK (char_length(details)<=1000 AND (confirmed OR btrim(details)<>''))
);
REVOKE ALL ON public.portal_delivery_checks,public.portal_delivery_answers FROM PUBLIC;

-- Only the newest attempt for the exact task can be acted on. A newer
-- event (particularly an operator hold) always supersedes the old form.
CREATE FUNCTION public.portal_delivery_history(cutoff timestamptz DEFAULT 'infinity')
RETURNS TABLE(request_id text,client_id text,class text,ready_event bigint,event bigint,
    reason text,url text,summary_en text,summary_da text,attempted_at timestamptz,state text,
    details text,confirmed boolean,page_hash text,signer text,task text,decided_at timestamptz,
    problem_event bigint,problem_details text)
LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
    SELECT DISTINCT ON (r.request_id,r.client_id,r.authorization_id)
        r.request_id,r.client_id,l.class,r.seq,e.seq,c.reason,c.url,c.summary_en,c.summary_da,r.recorded_at,
        CASE
          -- Neither a withdrawal nor a manual order completion has to
          -- write a queue event. Retire the corresponding forms and mail.
          WHEN EXISTS (SELECT 1 FROM public.portal_orders o JOIN public.portal_order_withdrawals v ON v.order_id=o.id
              WHERE o.client_id=r.client_id AND v.withdrawn_at<cutoff AND (o.request_id=r.request_id OR
                  o.id=(SELECT q.project_order_id FROM public.portal_requests q WHERE q.id=r.request_id))) THEN 'changed'
          WHEN e.kind='finished' OR l.class='project' AND EXISTS (
              SELECT 1 FROM public.portal_orders o JOIN public.portal_order_completions x ON x.order_id=o.id
              WHERE (o.request_id,o.client_id)=(r.request_id,r.client_id) AND x.completed_at<cutoff) THEN 'finished'
          WHEN e.seq=a.answer_event THEN 'reopened'
          WHEN e.seq<>c.result_event THEN CASE WHEN e.kind='resumed' THEN 'reopened' ELSE 'changed' END
          WHEN e.kind='ready' THEN 'waiting'
          WHEN e.kind='held' THEN 'stopped'
          ELSE 'retry'
        END,coalesce(a.details,''),coalesce(a.confirmed,false),c.page_hash,c.signer,r.authorization_id::text,e.recorded_at,
        first_value(CASE WHEN NOT a.confirmed THEN a.answer_event END) OVER verified,
        first_value(CASE WHEN NOT a.confirmed THEN a.details END) OVER verified
    FROM public.portal_delivery_checks c
    JOIN public.portal_work_events r ON r.seq=c.ready_event
    JOIN public.portal_work_leases l ON l.fence=r.fence
    JOIN LATERAL (SELECT x.* FROM public.portal_work_events x
        WHERE (x.request_id,x.client_id)=(r.request_id,r.client_id) AND x.authorization_id IS NOT DISTINCT FROM r.authorization_id
          AND x.recorded_at<cutoff ORDER BY x.seq DESC LIMIT 1) e ON true
    LEFT JOIN public.portal_delivery_answers a ON a.ready_event=r.seq AND a.answer_event<=e.seq
    WHERE r.recorded_at<cutoff
    -- Only a verified replacement supersedes the last customer report.
    -- A failed attempt can change the current state without solving it.
    WINDOW verified AS (PARTITION BY r.request_id,r.client_id,r.authorization_id,l.class
        ORDER BY (c.reason='') DESC,r.seq DESC)
    ORDER BY r.request_id,r.client_id,r.authorization_id,r.seq DESC
$$;
REVOKE ALL ON FUNCTION public.portal_delivery_history(timestamptz) FROM PUBLIC;

-- Called after portal_release_work_checked, in the same transaction. The
-- server, never the caller, supplies the verification result. A reserved
-- service identity distinguishes automatic decisions from human ones.
CREATE FUNCTION public.portal_apply_delivery(worker text,held_fence bigint,release_key text,
    fingerprint text,failure text,commit_id text,reviewed_by text,signed_by text,site text,
    page_digest text,english text,danish text,event_key text)
RETURNS bigint LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    report record;
    failed_before boolean;
    next_kind text;
    result bigint;
BEGIN
    SELECT e.*,l.class,e.release_transaction IS NOT DISTINCT FROM pg_current_xact_id() AS fresh INTO report
    FROM public.portal_work_events e JOIN public.portal_work_leases l ON l.fence=e.fence
    WHERE (l.actor_key,l.fence,e.submission_key,e.kind)=(worker,held_fence,release_key,'ready');
    IF NOT FOUND THEN RETURN -1; END IF;
    IF NOT report.fresh THEN
        RETURN CASE WHEN (SELECT c.proof_hash FROM public.portal_delivery_checks c
            WHERE c.ready_event=report.seq) IS DISTINCT FROM fingerprint THEN -1 ELSE 0 END;
    END IF;
    IF report.seq<>public.portal_work_latest_event(report.request_id,report.client_id,report.authorization_id)
        OR (failure='' AND (report.reference IS NULL OR reviewed_by=worker)) THEN RETURN -1; END IF;
    result := report.seq;
    IF failure<>'' THEN
        SELECT c.reason<>'' AND x.kind='resumed' INTO failed_before
        FROM public.portal_delivery_checks c JOIN public.portal_work_events x ON x.seq=c.result_event
        WHERE (x.request_id,x.client_id)=(report.request_id,report.client_id)
          AND x.authorization_id IS NOT DISTINCT FROM report.authorization_id
          AND NOT EXISTS (SELECT 1 FROM public.portal_work_events later
            WHERE (later.request_id,later.client_id)=(report.request_id,report.client_id)
              AND later.authorization_id IS NOT DISTINCT FROM report.authorization_id
              AND later.seq>x.seq AND later.seq<report.seq AND later.kind IN ('resumed','finished'))
        ORDER BY x.seq DESC LIMIT 1;
        next_kind := CASE WHEN failed_before THEN 'held' ELSE 'resumed' END;
    ELSIF report.class<>'project' THEN
        next_kind := 'finished';
    END IF;
    IF next_kind IS NOT NULL THEN
        IF public.portal_record_work_event(report.request_id,report.authorization_id,'urn:portal:delivery',
            'verification',NULL,report.seq,event_key,next_kind,CASE WHEN next_kind='held' THEN 'operator' END,
            NULL,report.client_id) IS DISTINCT FROM 'recorded' THEN RETURN -1; END IF;
        result := public.portal_work_latest_event(report.request_id,report.client_id,report.authorization_id);
    END IF;
    INSERT INTO public.portal_delivery_checks(ready_event,result_event,proof_hash,reason,head,reviewer,signer,url,page_hash,summary_en,summary_da)
    VALUES(report.seq,result,fingerprint,failure,commit_id,reviewed_by,signed_by,site,page_digest,english,danish);
    RETURN CASE WHEN failure='' THEN report.seq ELSE 0 END;
END;
$$;
REVOKE ALL ON FUNCTION public.portal_apply_delivery(text,bigint,text,text,text,text,text,text,text,text,text,text,text) FROM PUBLIC;

-- cspell:words ctid
-- Static, owner-only inventory. Scope expressions use bound arrays of requests,
-- orders and quote reservations. Never derive identifiers from caller input.
-- Keep even the cascading and protected branches here so a new foreign key
-- cannot silently bypass inspection. The catalogue test walks both cycles.
CREATE FUNCTION public.portal_project_inventory()
RETURNS TABLE(source text,section text,scope text)
LANGUAGE sql IMMUTABLE SET search_path=pg_catalog,pg_temp AS $$
 SELECT 'portal_'||t.name, v.kind, v.predicate
 FROM (VALUES
 ('projects','id=ANY($1)','requests'),
 ('other','id=ANY($1)','asked_kinds'),
 ('other','request_id=ANY($1)','application_details project_archives request_closures request_revisions'),
 ('offers','request_id=ANY($1)','agent_offer_drafts proposals proposal_acceptances proposal_declines proposal_reviews proposal_visibility'),
 ('orders','request_id=ANY($1)','orders'),
 ('other','order_id=ANY($2)','company_stripe_checkout_intents company_stripe_checkouts'),
 ('other','session_id IN (SELECT session_id FROM public.portal_company_stripe_checkouts WHERE order_id=ANY($2))','company_stripe_invoices'),
 ('other','order_id=ANY($2)','order_addons addon_ends addon_removals order_completions order_ends earlier_order_ends order_pace_choices order_withdrawals'),
 ('other','request_id=ANY($1)','service_fulfillments'),
 ('other','fulfillment_id IN (SELECT id FROM public.portal_service_fulfillments WHERE request_id=ANY($1))','service_consumers'),
 ('other','order_id=ANY($2)','pace_agreements'),
 ('other','change_id IN (SELECT id FROM public.portal_pace_agreements WHERE order_id=ANY($2))','pace_mail_deliveries pace_notice_receipts pace_withdrawals'),
 ('protected','request_id=ANY($1)','invoices credit_transfers credit_revisions preview_receipts'),
 ('protected','order_id=ANY($2)','launch_places card_checkout_preparations card_checkouts card_money card_refund_observations card_pace_intents order_charges charge_reversals invoice_mails'),
 ('protected','order_id=ANY($2)','card_cancellations earlier_card_cancellations withdrawal_settlements withdrawal_cancellations'),
 ('protected','change_id IN (SELECT change_id FROM public.portal_card_pace_intents WHERE order_id=ANY($2))','card_pace_applications card_pace_reversions card_pace_reversion_applications'),
 ('other','request_id=ANY($1)','hosted_domains hosted_websites hosting_entitlements hosting_period_heads hosting_period_revisions news_sites project_content_inventory'),
 ('bookings','id=ANY($3)','appointment_reservations'),
 ('other','reservation_id=ANY($3)','appointment_revisions appointment_calendar_intents appointment_calendar_attempts appointment_calendar_observations appointment_calendar_removals appointment_introductions appointment_introduction_cancellations'),
 ('files','order_id=ANY($2)','website_materials website_photos website_materials_completions'),
 ('files','request_id=ANY($1)','news_posts code_downloads code_snapshots'),
 ('messages','request_id=ANY($1)','code_mails offer_mails operator_mails progress_mails project_progress project_progress_answers project_progress_notes project_feedback feedback_follow_ups work_notices'),
 ('messages','order_id=ANY($2)','mail_outbox'),
 ('messages','outbox_id IN (SELECT id FROM public.portal_mail_outbox WHERE order_id=ANY($2))','mail_deliveries'),
 ('messages','outbox_id IN (SELECT id FROM public.portal_mail_outbox WHERE order_id=ANY($2)) OR pace_change_id IN (SELECT id FROM public.portal_pace_agreements WHERE order_id=ANY($2)) OR pace_withdrawal_id IN (SELECT w.id FROM public.portal_pace_withdrawals w JOIN public.portal_pace_agreements a ON a.id=w.change_id WHERE a.order_id=ANY($2))','order_mail_retries'),
 ('messages','work_event IN (SELECT seq FROM public.portal_work_events WHERE request_id=ANY($1))','agent_mails'),
 ('work','request_id=ANY($1)','work_approvals work_current work_revocations work_leases work_events work_targets project_handoffs maintenance_authorizations maintenance_revocations pace_releases'),
 ('work','request_id=ANY($1) OR customer_record=ANY($1)','work_pauses'),
 ('work','fence IN (SELECT fence FROM public.portal_work_leases WHERE request_id=ANY($1))','question_drafts'),
 ('work','draft IN (SELECT id FROM public.portal_question_drafts WHERE fence IN (SELECT fence FROM public.portal_work_leases WHERE request_id=ANY($1)))','question_reviews'),
 ('messages','event IN (SELECT seq FROM public.portal_work_events WHERE request_id=ANY($1))','work_replies'),
 ('work','ready_event IN (SELECT seq FROM public.portal_work_events WHERE request_id=ANY($1))','delivery_answers delivery_checks'),
 -- A review invitation belongs to the identity. Its citation becomes NULL.
 ('shared','handoff_event IN (SELECT finished_event FROM public.portal_project_handoffs WHERE request_id=ANY($1))','review_invitation_queue')
 ) AS v(kind,predicate,names) CROSS JOIN LATERAL unnest(string_to_array(v.names,' ')) AS t(name)
$$;
REVOKE ALL ON FUNCTION public.portal_project_inventory() FROM PUBLIC;

-- Include the row version as well as its physical identity. A replacement,
-- edit, new message or intervening claim invalidates an earlier confirmation
-- even when the totals are unchanged. No content leaves this function.
CREATE FUNCTION public.portal_project_snapshot(item text)
RETURNS TABLE(items text[], purchases text[], bookings text[], counts jsonb, token text, protected boolean)
LANGUAGE plpgsql STABLE SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    tab record;
    n bigint;
    total bigint;
    digest text;
    versions text := '';
    group_name text;
BEGIN
    WITH RECURSIVE tree(id) AS (
      SELECT item UNION
      SELECT r.id FROM tree JOIN public.portal_orders o ON o.request_id=tree.id
      JOIN public.portal_requests r ON r.project_order_id=o.id
    ) SELECT array_agg(id ORDER BY id) INTO items FROM tree;
    purchases := ARRAY(SELECT id FROM public.portal_orders WHERE request_id=ANY(items) ORDER BY id);
    bookings := ARRAY(SELECT id FROM public.portal_appointment_reservations WHERE quote_request_id=ANY(items) ORDER BY id);
    counts := jsonb_build_object('projects',1,'changes',cardinality(items)-1);
    protected := false;
    FOR tab IN SELECT * FROM public.portal_project_inventory() ORDER BY source LOOP
      EXECUTE format(
        'SELECT count(*), encode(sha256(convert_to(string_agg(v,'','' ORDER BY v),''UTF8'')),''hex'')
         FROM (SELECT xmin::text||ctid::text v FROM public.%I r WHERE %s) rows',
        tab.source,tab.scope)
        INTO n,digest USING items,purchases,bookings;
      IF n=0 THEN CONTINUE; END IF;
      versions := versions||tab.source||digest;
      IF tab.section='protected' THEN protected := true; END IF;
      IF tab.section IN ('projects','shared') THEN CONTINUE; END IF;
      group_name := CASE WHEN tab.section='protected' THEN 'other' ELSE tab.section END;
      total := coalesce((counts->>group_name)::bigint,0)+n;
      counts := counts||jsonb_build_object(group_name,total);
    END LOOP;
    token := encode(sha256(convert_to(item||versions,'UTF8')),'hex');
    RETURN NEXT;
END $$;
REVOKE ALL ON FUNCTION public.portal_project_snapshot(text) FROM PUBLIC;

-- Real accounting records never go through early deletion. The earliest
-- review date allows five complete calendar years from the latest evidence
-- and respects the longer portal deadline if the workspace also closed.
CREATE FUNCTION public.portal_project_review_date(workspace text, items text[], purchases text[])
RETURNS date LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
 SELECT greatest(
   (date_trunc('year',greatest(
      (SELECT max(recorded_at) FROM public.portal_proposal_acceptances WHERE request_id=ANY(items)),
      (SELECT max(placed_at) FROM public.portal_orders WHERE id=ANY(purchases)),
      (SELECT max(recorded_at) FROM public.portal_invoices WHERE request_id=ANY(items)),
      (SELECT max(recorded_at) FROM public.portal_credit_revisions WHERE request_id=ANY(items)),
      (SELECT max(greatest(updated_at,settled_at,void_at)) FROM public.portal_order_charges WHERE order_id=ANY(purchases)),
      (SELECT max(recorded_at) FROM public.portal_withdrawal_settlements WHERE order_id=ANY(purchases)),
      (SELECT max(e.received_at) FROM public.portal_card_refund_observations f
        JOIN public.portal_stripe_events e ON e.id=f.event_id WHERE f.order_id=ANY(purchases)),
      (SELECT max(recorded_at) FROM public.portal_card_money WHERE order_id=ANY(purchases)),
      (SELECT max(recorded_at) FROM public.portal_charge_reversals WHERE order_id=ANY(purchases)),
      (SELECT max(closed_at) FROM public.portal_project_archives WHERE request_id=ANY(items)),
      (SELECT max(closed_at) FROM public.portal_request_closures WHERE request_id=ANY(items))
    ) AT TIME ZONE 'Europe/Copenhagen')+interval '6 years')::date,
   (SELECT (closed_at AT TIME ZONE 'Europe/Copenhagen'+interval '3 years')::date
    FROM public.portal_workspace_settings WHERE workspace_id=workspace),
   (SELECT (max(greatest(a.recorded_at,n.recorded_at)) AT TIME ZONE 'Europe/Copenhagen'+interval '3 years')::date
    FROM public.portal_membership_transitions a LEFT JOIN public.portal_membership_transitions n ON n.previous_incarnation=a.incarnation
    WHERE a.client_id=workspace))
$$;
REVOKE ALL ON FUNCTION public.portal_project_review_date(text,text[],text[]) FROM PUBLIC;

-- An ended build can still host a site or owe a collection. Follow the
-- project's continuous hosting periods, including a move to another order.
CREATE FUNCTION public.portal_project_delete_service(items text[],who text,person text,epoch uuid)
RETURNS text LANGUAGE sql STABLE SET search_path=pg_catalog,pg_temp AS $$
 WITH periods AS (
    SELECT o.id,o.request_id,o.client_id,o.placed_at,o.monthly_minor,
      public.portal_work_repository(o.request_id,o.client_id) AS repository,
      least(w.withdrawn_at,(coalesce(x.last_month,e.last_month)+interval '1 month') AT TIME ZONE
        (CASE WHEN o.collection='card' OR o.company_test_checkout THEN 'UTC' ELSE 'Europe/Copenhagen' END)) AS ends_at
    FROM public.portal_orders o
    LEFT JOIN public.portal_order_withdrawals w ON w.order_id=o.id
    LEFT JOIN public.portal_order_ends e ON e.order_id=o.id
    LEFT JOIN public.portal_earlier_order_ends x ON x.order_id=o.id
    WHERE o.client_id IN (SELECT client_id FROM public.portal_requests WHERE id=ANY(items))
 ), hosting AS (
    SELECT p.*, CASE WHEN p.ends_at IS NULL OR p.ends_at<=p.placed_at OR p.monthly_minor=0 OR p.repository IS NULL THEN p.ends_at
      ELSE (SELECT upper(span) FROM unnest((
        SELECT range_agg(tstzrange(r.placed_at,r.ends_at,'[)')) FROM periods r
        WHERE r.client_id=p.client_id AND r.repository=p.repository AND r.monthly_minor>0
          AND (r.ends_at IS NULL OR r.ends_at>r.placed_at)
      )) AS span WHERE span @> p.placed_at) END AS until
    FROM periods p WHERE p.request_id=ANY(items)
 )
 SELECT CASE
  WHEN EXISTS (SELECT 1 FROM hosting WHERE monthly_minor>0 AND (until IS NULL OR until>statement_timestamp()))
    -- A saved address on an old, never ordered request has no service
    -- behind it. Keep ambiguous addresses while access is still open.
    OR EXISTS (SELECT 1 FROM public.portal_requests q WHERE q.id=ANY(items)
      AND (EXISTS (SELECT 1 FROM public.portal_hosted_websites WHERE request_id=q.id)
        OR EXISTS (SELECT 1 FROM public.portal_hosted_domains WHERE request_id=q.id))
      AND NOT EXISTS (SELECT 1 FROM hosting WHERE request_id=q.id AND monthly_minor>0)
      AND NOT EXISTS (SELECT 1 FROM public.portal_workspace_settings WHERE workspace_id=q.client_id AND closed_at IS NOT NULL))
    OR EXISTS (SELECT 1 FROM public.portal_hosting_period_heads h
      JOIN public.portal_hosting_period_revisions p USING(request_id,client_id,period_id,revision)
      WHERE h.request_id=ANY(items) AND p.state<>'cancelled' AND p.ends_at>statement_timestamp())
    THEN 'hosting'
  WHEN EXISTS (SELECT 1 FROM public.portal_code_snapshots WHERE request_id=ANY(items) AND collect_until>statement_timestamp())
    OR EXISTS (SELECT 1 FROM hosting h
      CROSS JOIN LATERAL public.portal_project_collection(h.request_id,h.client_id,who,person,epoch,true) a
      WHERE a.state<>'pending' AND greatest(a.collect_from,h.until)>statement_timestamp()-interval '30 days'
        AND NOT EXISTS (SELECT 1 FROM public.portal_code_downloads d
          WHERE (d.request_id,d.client_id,d.repository)=(h.request_id,h.client_id,h.repository)
            AND d.downloaded_at>=greatest(a.collect_from,h.until) AND d.work_revisions IS NOT NULL AND NOT d.work_omitted))
    THEN 'collection'
  ELSE '' END
$$;
REVOKE ALL ON FUNCTION public.portal_project_delete_service(text[],text,text,uuid) FROM PUBLIC;

-- The page, its displayed title and the entire inventory share one snapshot.
-- Never wait on a writer or reserve the worker queue just to display a page.
CREATE FUNCTION public.portal_project_delete_preview(item text, who text, person text, epoch uuid)
RETURNS TABLE(reason text, eligible_on date, counts jsonb, token text)
LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    workspace text;
    plan record;
    trouble text;
BEGIN
    reason := 'unavailable';
    counts := '{}'::jsonb;
    token := '';
    SELECT q.client_id INTO workspace FROM public.portal_requests q
      WHERE q.id=item AND q.project_order_id IS NULL;
    IF NOT FOUND OR NOT EXISTS (SELECT 1 FROM public.portal_memberships m WHERE NOT m.revoked
        AND (m.issuer,m.subject,m.incarnation,m.role)=(who,person,epoch,'operator'))
    THEN RETURN NEXT; RETURN; END IF;
    SELECT * INTO plan FROM public.portal_project_snapshot(item);
    counts := plan.counts;
    -- The agreement must belong to this order. A company label or test flag
    -- alone cannot erase a customer acceptance, charge or payment.
    IF plan.protected
      OR EXISTS (SELECT 1 FROM public.portal_proposal_acceptances a
        WHERE a.request_id=ANY(plan.items) AND NOT EXISTS (
          SELECT 1 FROM public.portal_orders o WHERE (o.acceptance_id,o.request_id,o.client_id)=(a.id,a.request_id,a.client_id)))
      OR EXISTS (SELECT 1 FROM public.portal_orders o WHERE o.id=ANY(plan.purchases)
        AND ((o.collection,o.client_id,o.internal_funding_workspace) IS DISTINCT FROM ('internal','devantler-tech','devantler-tech')
          OR NOT EXISTS (SELECT 1 FROM public.portal_proposal_acceptances a
            WHERE (a.id,a.request_id,a.client_id)=(o.acceptance_id,o.request_id,o.client_id))))
      OR EXISTS (SELECT 1 FROM public.portal_work_approvals a WHERE a.request_id=ANY(plan.items)
        AND (a.amount_minor<>0 OR a.internal_funding_workspace IS DISTINCT FROM 'devantler-tech'))
    THEN
      reason := 'records';
      eligible_on := public.portal_project_review_date(workspace,plan.items,plan.purchases);
      RETURN NEXT; RETURN;
    END IF;
    -- For ordered work the build receipt alone is not an archive.
    IF NOT EXISTS (SELECT 1 FROM public.portal_project_archives WHERE request_id=item)
      AND NOT EXISTS (SELECT 1 FROM public.portal_request_closures c WHERE c.request_id=item
        AND (c.client_subject IS NOT NULL OR cardinality(plan.purchases)=0))
      -- A closed workspace may predate individual archives. Its unordered
      -- requests need the same inventory and active service checks too.
      AND NOT (cardinality(plan.purchases)=0 AND EXISTS (SELECT 1 FROM public.portal_workspace_settings
        WHERE workspace_id=workspace AND closed_at IS NOT NULL))
    THEN reason := 'not-closed'; RETURN NEXT; RETURN; END IF;
    trouble := public.portal_project_close_reason(item);
    IF trouble<>'' THEN
      reason := CASE WHEN trouble IN ('hosting','payment') THEN trouble ELSE 'work' END;
    ELSIF EXISTS (SELECT 1 FROM public.portal_work_leases WHERE request_id=ANY(plan.items)
        AND released_at IS NULL AND expires_at>clock_timestamp())
      -- A corrected mistake alone is no conflict. Work that was done in a repository
      -- another customer also has stays on record, as it does for the code download.
      OR EXISTS (SELECT 1 FROM public.portal_work_targets a JOIN public.portal_work_targets b USING(repository)
        WHERE a.request_id=ANY(plan.items) AND b.client_id<>a.client_id
          AND ((public.portal_work_repository(a.request_id,a.client_id)=a.repository
              AND public.portal_work_repository(b.request_id,b.client_id)=b.repository)
            OR EXISTS (SELECT 1 FROM public.portal_work_leases l
              WHERE l.repository=a.repository AND l.client_id=a.client_id)))
      OR (coalesce((SELECT p.paused FROM public.portal_work_pauses p WHERE p.client_id=workspace
        AND p.request_id IS NULL ORDER BY p.seq DESC LIMIT 1),false)
        AND NOT EXISTS (SELECT 1 FROM public.portal_requests WHERE client_id=workspace AND id<>ALL(plan.items)))
    THEN reason := 'work';
    -- Closing accepts a confirmed future end. Deletion waits for it.
    ELSIF EXISTS (SELECT 1 FROM public.portal_company_stripe_checkouts WHERE order_id=ANY(plan.purchases)
        AND subscription_id IS NOT NULL AND (cancel_at IS NULL OR cancel_at>clock_timestamp()))
    THEN reason := 'payment';
    ELSIF EXISTS (SELECT 1 FROM public.portal_appointment_revisions a WHERE a.reservation_id=ANY(plan.bookings)
        AND (a.held_until>clock_timestamp() OR (a.ends_at>clock_timestamp()
          AND EXISTS (SELECT 1 FROM public.portal_orders o WHERE o.appointment_reservation_id=a.reservation_id))))
      OR EXISTS (SELECT 1 FROM public.portal_appointment_introductions WHERE reservation_id=ANY(plan.bookings))
      OR EXISTS (SELECT 1 FROM public.portal_orders WHERE appointment_reservation_id=ANY(plan.bookings) AND id<>ALL(plan.purchases))
    THEN reason := 'booking';
    ELSE
      reason := public.portal_project_delete_service(plan.items,who,person,epoch);
      IF reason='' THEN
        reason := 'eligible';
        token := plan.token;
      END IF;
    END IF;
    RETURN NEXT;
END $$;
REVOKE ALL ON FUNCTION public.portal_project_delete_preview(text,text,text,uuid) FROM PUBLIC;

-- Writers lock every sibling before the workspace. Only after the parents
-- and the queue are stable can we wait for outstanding dependent writes.
CREATE FUNCTION public.portal_project_delete_state(item text, who text, person text, epoch uuid)
RETURNS TABLE(reason text, eligible_on date, counts jsonb, token text)
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    workspace text;
    tab record;
    plan record;
BEGIN
    SELECT client_id INTO workspace FROM public.portal_requests WHERE id=item AND project_order_id IS NULL;
    IF FOUND THEN
      IF NOT public.portal_lock_workspace_projects(ARRAY[workspace]) THEN
        reason := 'changed';
        token := '';
        counts := '{}'::jsonb;
        RETURN NEXT;
        RETURN;
      END IF;
      IF public.portal_cleanup_operator(who,person,epoch) THEN
        PERFORM public.portal_lock_work_slot(item,workspace,NULL,NULL);
        SELECT * INTO plan FROM public.portal_project_snapshot(item);
        FOR tab IN SELECT * FROM public.portal_project_inventory() ORDER BY source LOOP
          EXECUTE format('SELECT 1 FROM public.%I WHERE %s FOR UPDATE',tab.source,tab.scope)
            USING plan.items,plan.purchases,plan.bookings;
        END LOOP;
      END IF;
    END IF;
    RETURN QUERY SELECT * FROM public.portal_project_delete_preview(item,who,person,epoch);
END $$;
REVOKE ALL ON FUNCTION public.portal_project_delete_state(text,text,text,uuid) FROM PUBLIC;

-- Run in the browser's transaction, including all projects on a single
-- confirmation. Lock in delivery order, wait for writers, then take a fresh
-- snapshot. Every referencing insert now also needs a locked parent row.
CREATE FUNCTION public.portal_delete_project(item text, who text, person text, epoch uuid, expected text)
RETURNS text LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    workspace text;
    plan record;
    checked record;
    sibling text;
    remaining text[];
    leaf text;
BEGIN
    IF expected IS NULL OR expected='' THEN RETURN 'unavailable'; END IF;
    SELECT * INTO checked FROM public.portal_project_delete_state(item,who,person,epoch);
    SELECT client_id INTO workspace FROM public.portal_requests WHERE id=item AND project_order_id IS NULL;
    IF NOT FOUND THEN RETURN 'changed'; END IF;
    IF checked.reason<>'eligible' THEN RETURN checked.reason; END IF;
    SELECT * INTO plan FROM public.portal_project_snapshot(item);
    IF checked.token IS DISTINCT FROM expected OR plan.token IS DISTINCT FROM expected THEN RETURN 'changed'; END IF;

    -- The pause belongs to the whole workspace. Preserve its history and
    -- latest decision on another project, even if it is currently lifted.
    SELECT id INTO sibling FROM public.portal_requests WHERE client_id=workspace
      AND id<>ALL(plan.items) AND project_order_id IS NULL ORDER BY id LIMIT 1 FOR KEY SHARE;
    IF FOUND THEN
      UPDATE public.portal_work_pauses SET customer_record=sibling WHERE customer_record=ANY(plan.items);
    END IF;

    -- Follow retention's dependency order. Only internal orders reach here.
    DELETE FROM public.portal_mail_deliveries WHERE outbox_id IN
      (SELECT id FROM public.portal_mail_outbox WHERE order_id=ANY(plan.purchases));
    DELETE FROM public.portal_mail_outbox WHERE order_id=ANY(plan.purchases);
    DELETE FROM public.portal_order_withdrawals WHERE order_id=ANY(plan.purchases);
    DELETE FROM public.portal_order_completions WHERE order_id=ANY(plan.purchases);
    DELETE FROM public.portal_work_current WHERE request_id=ANY(plan.items);
    DELETE FROM public.portal_work_revocations WHERE request_id=ANY(plan.items);
    DELETE FROM public.portal_work_approvals WHERE request_id=ANY(plan.items);
    DELETE FROM public.portal_earlier_order_ends WHERE order_id=ANY(plan.purchases);
    DELETE FROM public.portal_order_ends WHERE order_id=ANY(plan.purchases);
    DELETE FROM public.portal_addon_removals WHERE order_id=ANY(plan.purchases);
    DELETE FROM public.portal_addon_ends WHERE order_id=ANY(plan.purchases);
    DELETE FROM public.portal_order_addons WHERE order_id=ANY(plan.purchases);
    DELETE FROM public.portal_service_consumers WHERE fulfillment_id IN
      (SELECT id FROM public.portal_service_fulfillments WHERE request_id=ANY(plan.items));
    DELETE FROM public.portal_service_fulfillments WHERE request_id=ANY(plan.items);
    DELETE FROM public.portal_maintenance_revocations WHERE request_id=ANY(plan.items);
    DELETE FROM public.portal_maintenance_authorizations WHERE request_id=ANY(plan.items);
    DELETE FROM public.portal_hosting_period_heads WHERE request_id=ANY(plan.items);
    DELETE FROM public.portal_hosting_period_revisions WHERE request_id=ANY(plan.items);
    DELETE FROM public.portal_hosting_entitlements WHERE request_id=ANY(plan.items);
    DELETE FROM public.portal_request_closures WHERE request_id=ANY(plan.items);

    -- A change refers back to its parent's order. Remove leaves first.
    remaining := plan.items;
    WHILE cardinality(remaining)>0 LOOP
      SELECT r.id INTO STRICT leaf FROM public.portal_requests r WHERE r.id=ANY(remaining)
        AND NOT EXISTS (SELECT 1 FROM public.portal_orders o JOIN public.portal_requests c
          ON c.project_order_id=o.id WHERE o.request_id=r.id) ORDER BY r.id LIMIT 1;
      DELETE FROM public.portal_orders WHERE request_id=leaf;
      DELETE FROM public.portal_proposal_reviews WHERE request_id=leaf;
      DELETE FROM public.portal_proposal_acceptances WHERE request_id=leaf;
      DELETE FROM public.portal_proposal_visibility WHERE request_id=leaf;
      DELETE FROM public.portal_appointment_reservations WHERE quote_request_id=leaf;
      DELETE FROM public.portal_proposals WHERE request_id=leaf;
      DELETE FROM public.portal_requests WHERE id=leaf;
      remaining := array_remove(remaining,leaf);
    END LOOP;
    INSERT INTO public.portal_operator_audit(actor_issuer,actor_subject,actor_kind,action,target,outcome)
      VALUES(who,person,'operator','projects.delete',item,'allowed');
    RETURN 'deleted';
END $$;
REVOKE ALL ON FUNCTION public.portal_delete_project(text,text,text,uuid,text) FROM PUBLIC;

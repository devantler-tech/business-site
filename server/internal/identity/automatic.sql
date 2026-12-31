-- Existing decisions remain manual. Record the exact wording as shown and
-- bind automatic approval to one member and one uninterrupted opt-in.
ALTER TABLE public.portal_suggestion_events
    ADD COLUMN live_head text CHECK (live_head ~ '^[0-9a-f]{40}$'),
    ADD COLUMN automatic boolean NOT NULL DEFAULT false,
    ADD COLUMN consent bigint REFERENCES public.portal_suggestion_events(seq) DEFERRABLE INITIALLY DEFERRED,
    ADD COLUMN wording text,
    ADD COLUMN language text CHECK (language IN ('da','en')),
    ADD COLUMN reverses bigint UNIQUE REFERENCES public.portal_work_events(seq) DEFERRABLE INITIALLY DEFERRED,
    ADD COLUMN undo_request text REFERENCES public.portal_requests(id) DEFERRABLE INITIALLY DEFERRED,
    DROP CONSTRAINT portal_suggestion_events_state_check,
    DROP CONSTRAINT portal_suggestion_events_check,
    ADD CONSTRAINT suggestion_states CHECK (state IN ('enable','disable','build','ready','accepted','changed','refused','withdrawn','live',
        'auto-on','auto-off','auto-stopped','undo')),
    ADD CONSTRAINT suggestion_setting CHECK ((feature IS NULL)=(state IN ('enable','disable','auto-on','auto-off','auto-stopped'))),
    ADD CONSTRAINT suggestion_text CHECK (state<>'auto-on' OR (wording<>'' AND wording IS NOT NULL AND language IS NOT NULL AND member IS NOT NULL)),
    ADD CONSTRAINT suggestion_undo CHECK ((state='undo')=(reverses IS NOT NULL AND undo_request IS NOT NULL)),
    ADD CONSTRAINT suggestion_consent CHECK (NOT automatic OR (state IN ('ready','live') AND consent IS NOT NULL));
ALTER TABLE public.portal_work_notices DROP CONSTRAINT portal_work_notices_kind_check,
    ADD CONSTRAINT portal_work_notices_kind_check CHECK (kind IN ('delivery','question','suggestion','automatic'));

CREATE FUNCTION public.portal_automatic_consent(item text, workspace text)
RETURNS bigint LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
 SELECT a.seq FROM (SELECT * FROM public.portal_suggestion_events WHERE project=item AND client_id=workspace
     AND feature IS NULL ORDER BY seq DESC LIMIT 1) a
 JOIN public.portal_memberships m ON (m.incarnation,m.client_id,m.role)=(a.member,workspace,'client') AND NOT m.revoked
 WHERE a.state='auto-on' AND public.portal_suggestion_paid(item,workspace)
 AND EXISTS (SELECT 1 FROM (SELECT * FROM public.portal_suggestion_events
    WHERE project=item AND state IN ('enable','disable') ORDER BY seq DESC LIMIT 1) choice
    JOIN public.portal_memberships original ON (original.incarnation,original.client_id,original.role)=(choice.member,workspace,'client')
    WHERE choice.state='enable' AND NOT original.revoked)
$$;
REVOKE ALL ON FUNCTION public.portal_automatic_consent(text,text) FROM PUBLIC;

-- A later opt-in cannot approve an older preview. No answer and no new
-- preference can promote a change that always needed an explicit yes.
CREATE FUNCTION public.portal_automatic_allowed(item text)
RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
 SELECT EXISTS (SELECT 1 FROM (SELECT * FROM public.portal_suggestion_events e
   WHERE e.feature=item ORDER BY e.seq DESC LIMIT 1) current_item
 WHERE current_item.state='ready' AND current_item.automatic
   AND current_item.preview->>'SafeForAutomatic'='true'
   AND current_item.recorded_at>statement_timestamp()-interval '720 hours'
   AND current_item.consent=public.portal_automatic_consent(current_item.project,current_item.client_id))
$$;
REVOKE ALL ON FUNCTION public.portal_automatic_allowed(text) FROM PUBLIC;

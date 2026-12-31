-- A revision has one author. Existing customer revisions keep their author.
-- cspell:words cntrl
ALTER TABLE public.portal_request_revisions
    ADD COLUMN operator_incarnation uuid,
    ALTER COLUMN client_incarnation DROP NOT NULL,
    ADD CONSTRAINT portal_revision_author CHECK (num_nonnulls(client_incarnation,operator_incarnation)=1);

-- After acceptance only the display name can change. Do not advance the
-- request revision that the accepted offer, payments and work refer to.
CREATE TABLE public.portal_project_titles (
    request_id text NOT NULL,
    client_id text NOT NULL,
    version integer NOT NULL CHECK (version>0),
    title text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 120),
    operator_incarnation uuid NOT NULL,
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (request_id,client_id,version),
    FOREIGN KEY (request_id,client_id) REFERENCES public.portal_requests(id,client_id) ON DELETE CASCADE
);
REVOKE ALL ON public.portal_project_titles FROM PUBLIC;

CREATE FUNCTION public.portal_edit_project(
    item text, who text, person text, epoch uuid, seen_revision integer, seen_title integer, seen_offer integer,
    new_title text, new_brief text, new_product text, nonce text, compatible text[], seen_name text
) RETURNS text LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
    q public.portal_requests%ROWTYPE;
    r public.portal_request_revisions%ROWTYPE;
    label public.portal_project_titles%ROWTYPE;
    offer public.portal_proposal_visibility%ROWTYPE;
    locked boolean;
    withdraw_open boolean;
    old_title text;
BEGIN
    -- Same lock as customer revisions, sharing, acceptance and ordering.
    PERFORM pg_advisory_xact_lock(1869820518,hashtext(item));
    SELECT * INTO q FROM public.portal_requests WHERE id=item AND project_order_id IS NULL FOR UPDATE;
    IF NOT FOUND OR NOT public.portal_cleanup_operator(who,person,epoch) THEN RETURN 'missing'; END IF;
    SELECT * INTO r FROM public.portal_request_revisions WHERE request_id=item ORDER BY revision DESC LIMIT 1;
    SELECT * INTO label FROM public.portal_project_titles WHERE request_id=item ORDER BY version DESC LIMIT 1;
    SELECT * INTO offer FROM public.portal_proposal_visibility WHERE request_id=item ORDER BY event DESC LIMIT 1;
    IF (seen_revision,seen_title,seen_offer) IS DISTINCT FROM
        (coalesce(r.revision,0),coalesce(label.version,0),coalesce(offer.event,0)) THEN RETURN 'changed'; END IF;

    locked := EXISTS (SELECT 1 FROM public.portal_proposal_acceptances WHERE request_id=item)
           OR EXISTS (SELECT 1 FROM public.portal_orders WHERE request_id=item);
    IF locked AND (new_brief IS NOT NULL OR new_product IS NOT NULL) THEN RETURN 'changed'; END IF;
    IF new_title IS NULL OR new_title !~ '[^[:space:]]' OR new_title ~ '[[:cntrl:]]' OR char_length(new_title)>120
       OR NOT locked AND (new_product IS NULL OR new_product NOT IN ('app','website','service','other')
         OR new_brief IS NULL OR new_brief !~ '[^[:space:]]' OR char_length(new_brief)>1200
         OR translate(new_brief,E'\n\t','') ~ '[[:cntrl:]]') THEN RETURN 'invalid'; END IF;
    old_title := coalesce(label.title,r.title,(SELECT title FROM public.portal_application_details WHERE request_id=item),q.title);
    -- A registered application can refresh its name without a request revision.
    IF seen_name IS DISTINCT FROM old_title THEN RETURN 'changed'; END IF;
    IF new_title=old_title AND (locked OR (new_product,new_brief)=(coalesce(r.product,q.product),coalesce(r.brief,q.brief)))
       THEN RETURN 'unchanged'; END IF;

    -- An earlier acceptance locks the brief, but a replacement can still
    -- be awaiting a decision. Only withdraw the version awaiting review.
    withdraw_open := offer.action='share' AND NOT EXISTS (
      SELECT 1 FROM public.portal_proposal_acceptances a
        WHERE (a.request_id,a.proposal_version)=(item,offer.proposal_version)
      UNION ALL SELECT 1 FROM public.portal_proposal_declines d
        WHERE (d.request_id,d.proposal_version)=(item,offer.proposal_version)
      UNION ALL SELECT 1 FROM public.portal_orders WHERE request_id=item);
    IF withdraw_open THEN
        IF offer.event>=100 THEN RETURN 'changed'; END IF;
        INSERT INTO public.portal_proposal_visibility(request_id,client_id,event,expected_event,proposal_version,
          expected_proposal,action,submission_key,operator_issuer,operator_subject)
        SELECT item,q.client_id,offer.event+1,offer.event,offer.proposal_version,max(version),'withdraw',nonce,who,person
          FROM public.portal_proposals WHERE request_id=item;
    END IF;
    IF locked THEN
      INSERT INTO public.portal_project_titles(request_id,client_id,version,title,operator_incarnation)
        VALUES(item,q.client_id,seen_title+1,new_title,epoch);
    ELSE
      -- Keep the customer's compatible choices when moving between products.
      INSERT INTO public.portal_request_revisions(request_id,client_id,revision,submission_key,operator_incarnation,
        product,title,brief,request_hosting,request_pace,request_addons)
      VALUES(item,q.client_id,seen_revision+1,nonce,epoch,new_product,new_title,new_brief,
        CASE WHEN new_product='other' THEN '' ELSE coalesce(r.request_hosting,q.request_hosting) END,
        CASE WHEN new_product='other' THEN '' ELSE coalesce(r.request_pace,q.request_pace) END,
        CASE WHEN new_product=coalesce(r.product,q.product) THEN coalesce(r.request_addons,q.request_addons)
          ELSE ARRAY(SELECT addon FROM unnest(coalesce(r.request_addons,q.request_addons)) addon
            WHERE addon=ANY(compatible)) END);
    END IF;
    INSERT INTO public.portal_operator_audit(actor_issuer,actor_subject,actor_kind,action,target,outcome)
      SELECT who,person,'operator',a.action,item,'allowed' FROM (VALUES
        ('projects.title',new_title<>old_title),
        ('projects.description',NOT locked AND new_brief<>coalesce(r.brief,q.brief)),
        ('projects.kind',NOT locked AND new_product<>coalesce(r.product,q.product)),
        ('projects.withdraw',withdraw_open)) a(action,changed)
      WHERE a.changed;
    RETURN 'saved';
END $$;
REVOKE ALL ON FUNCTION public.portal_edit_project(text,text,text,uuid,integer,integer,integer,text,text,text,text,text[],text) FROM PUBLIC;

-- cspell:words userbyid
-- The web role already inserts customer revisions. A direct insert cannot
-- claim the author of an owner-mediated operator revision.
CREATE FUNCTION public.portal_require_revision_author()
RETURNS trigger LANGUAGE plpgsql SECURITY INVOKER SET search_path=pg_catalog,pg_temp AS $$
BEGIN
    IF NEW.operator_incarnation IS NOT NULL AND current_user IS DISTINCT FROM
       (SELECT pg_get_userbyid(relowner) FROM pg_class WHERE oid=TG_RELID)
    THEN RAISE EXCEPTION 'Only the project editor may name an operator' USING ERRCODE='42501';
    END IF;
    RETURN NEW;
END $$;
REVOKE ALL ON FUNCTION public.portal_require_revision_author() FROM PUBLIC;
CREATE TRIGGER portal_revision_author BEFORE INSERT ON public.portal_request_revisions
 FOR EACH ROW EXECUTE FUNCTION public.portal_require_revision_author();

-- Include title changes in both the counts and the confirmation fingerprint.
ALTER FUNCTION public.portal_project_inventory() RENAME TO portal_project_inventory_v165;
CREATE FUNCTION public.portal_project_inventory()
RETURNS TABLE(source text,section text,scope text)
LANGUAGE sql IMMUTABLE SET search_path=pg_catalog,pg_temp AS $$
 SELECT * FROM public.portal_project_inventory_v165()
 UNION ALL SELECT 'portal_project_titles','other','request_id=ANY($1)'
$$;
REVOKE ALL ON FUNCTION public.portal_project_inventory() FROM PUBLIC;

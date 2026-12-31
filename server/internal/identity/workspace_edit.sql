-- cspell:words cntrl
-- The workspace name and the two addresses belong to the same customer.
-- Keep the sign-in, tax details, invoice preference and all order records intact.
CREATE FUNCTION public.portal_edit_workspace(
  who text, person text, epoch uuid, workspace text, expected_name text, new_name text,
  expected_revision bigint, contact_name text, contact_email text, invoice_address text
) RETURNS boolean
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
DECLARE
  prior public.portal_contacts%ROWTYPE;
  contact_changed boolean;
  invoice_changed boolean;
BEGIN
  PERFORM pg_advisory_xact_lock(1869820525,hashtext(workspace));
  IF public.portal_cleanup_operator(who,person,epoch) IS NOT TRUE
    OR workspace IS NULL OR workspace='devantler-tech'
    OR EXISTS (SELECT 1 FROM public.portal_memberships WHERE client_id=workspace AND role='operator')
    OR new_name IS NULL OR length(btrim(new_name)) NOT BETWEEN 1 AND 100
    OR expected_name IS NULL OR contact_name IS NULL OR contact_email IS NULL OR invoice_address IS NULL
    OR concat(new_name,contact_name,contact_email,invoice_address) ~ '[[:cntrl:]]'
  THEN RETURN false; END IF;
  PERFORM 1 FROM public.portal_workspaces i LEFT JOIN public.portal_workspace_settings s ON s.workspace_id=i.id
    WHERE i.id=workspace AND s.closed_at IS NULL AND coalesce(s.display_name,i.id)=expected_name FOR UPDATE OF i;
  IF NOT FOUND THEN RETURN false; END IF;
  SELECT * INTO prior FROM public.portal_contacts WHERE client_id=workspace FOR UPDATE;
  IF expected_revision IS DISTINCT FROM coalesce(prior.revision,0) THEN RETURN false; END IF;

  contact_changed := (contact_name,contact_email) IS DISTINCT FROM (coalesce(prior.name,''),coalesce(prior.email,''));
  invoice_changed := invoice_address IS DISTINCT FROM coalesce(prior.invoice_email,'');
  IF contact_changed OR invoice_changed THEN
    IF length(btrim(contact_name)) NOT BETWEEN 1 AND 120 OR contact_email !~ '^[^[:space:]@]+@[^[:space:]@]+$'
      OR (invoice_address<>'' AND invoice_address !~ '^[^[:space:]@]+@[^[:space:]@]+$')
    THEN RETURN false; END IF;
    IF expected_revision=0 THEN
      INSERT INTO public.portal_contacts(client_id,name,email,invoice_email,revision)
        VALUES(workspace,contact_name,contact_email,invoice_address,1) ON CONFLICT DO NOTHING;
      IF NOT FOUND THEN RETURN false; END IF;
    ELSE
      UPDATE public.portal_contacts SET name=contact_name,email=contact_email,invoice_email=invoice_address,
        email_verified=false,email_verified_at=NULL,revision=revision+1,updated_at=clock_timestamp()
        WHERE client_id=workspace;
    END IF;
  END IF;
  IF new_name<>expected_name THEN
    INSERT INTO public.portal_workspace_settings(workspace_id,display_name) VALUES(workspace,new_name)
      ON CONFLICT(workspace_id) DO UPDATE SET display_name=EXCLUDED.display_name;
  END IF;
  -- Record only the fields affected, never the previous or new personal data.
  INSERT INTO public.portal_operator_audit(actor_issuer,actor_subject,actor_kind,action,target,outcome)
    SELECT who,person,'operator',kind,workspace,'allowed' FROM (VALUES
      ('workspaces.rename',new_name<>expected_name),
      ('workspaces.contact',contact_changed),
      ('workspaces.invoice-email',invoice_changed)) AS changes(kind,changed) WHERE changed;
  RETURN true;
END;
$$;
REVOKE ALL ON FUNCTION public.portal_edit_workspace(text,text,uuid,text,text,text,bigint,text,text,text) FROM PUBLIC;

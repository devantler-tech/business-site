-- The runtime has read-only access to the company funding grant.
CREATE FUNCTION public.portal_lock_company_workspace() RETURNS boolean
LANGUAGE sql VOLATILE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
  SELECT EXISTS (
    SELECT 1 FROM public.portal_internal_funding_workspaces
    WHERE workspace_id='devantler-tech' FOR SHARE
  );
$$;
REVOKE ALL ON FUNCTION public.portal_lock_company_workspace() FROM PUBLIC;

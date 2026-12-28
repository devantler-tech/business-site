-- When a customer opened the workspace by signing up (#1860). It is empty for a
-- workspace we invited somebody to.
ALTER TABLE public.portal_workspace_settings ADD COLUMN signed_up_at timestamptz;

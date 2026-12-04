CREATE TABLE public.portal_internal_funding_workspaces (
    workspace_id text PRIMARY KEY CHECK (workspace_id = 'devantler-tech')
        REFERENCES public.portal_workspaces(id) ON DELETE CASCADE
);
REVOKE ALL ON public.portal_internal_funding_workspaces FROM PUBLIC;

ALTER TABLE public.portal_orders
    DROP CONSTRAINT portal_orders_collection_check,
    ADD CONSTRAINT portal_orders_collection_check CHECK (collection IN ('invoice', 'card', 'internal')),
    ADD COLUMN internal_funding_workspace text GENERATED ALWAYS AS (
        CASE WHEN collection = 'internal' THEN client_id END
    ) STORED REFERENCES public.portal_internal_funding_workspaces(workspace_id);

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

ALTER TABLE public.portal_orders
    ADD CONSTRAINT portal_order_internal_work_binding UNIQUE (id, internal_funding_workspace);

ALTER TABLE public.portal_work_approvals
    DROP CONSTRAINT portal_work_approval_one_binding,
    DROP CONSTRAINT portal_work_approvals_check,
    ADD COLUMN internal_funding_workspace text GENERATED ALWAYS AS (
        CASE WHEN order_id IS NOT NULL AND charge_period IS NULL THEN client_id END
    ) STORED,
    ADD CONSTRAINT portal_work_approval_internal_order
        FOREIGN KEY (order_id, internal_funding_workspace)
        REFERENCES public.portal_orders(id, internal_funding_workspace),
    ADD CONSTRAINT portal_work_approval_one_binding CHECK (
        (invoice_sequence IS NOT NULL AND order_id IS NULL AND charge_period IS NULL)
        OR (invoice_sequence IS NULL AND order_id IS NOT NULL)
    ),
    ADD CONSTRAINT portal_work_approval_funded_amount CHECK (
        amount_minor BETWEEN 0 AND 1000000000 AND net_minor + vat_minor = amount_minor
        AND (amount_minor = 0) = (internal_funding_workspace IS NOT NULL)
    );

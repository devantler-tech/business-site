ALTER TABLE portal_orders
  ADD CONSTRAINT portal_order_project_workspace UNIQUE (id,client_id);

-- Check the complete workspace purge at commit. A project order is deleted
-- before the requests and proposal records that share its workspace.
ALTER TABLE portal_requests
  ADD COLUMN project_order_id text,
  ADD CONSTRAINT portal_request_project_workspace
    FOREIGN KEY (project_order_id,client_id) REFERENCES portal_orders(id,client_id)
    DEFERRABLE INITIALLY DEFERRED;

CREATE INDEX portal_requests_project_order ON portal_requests(project_order_id,client_id)
  WHERE project_order_id IS NOT NULL;

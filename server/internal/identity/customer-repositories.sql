-- v176 (#2368). Which GitHub repository a customer has connected. It holds numbers only, because
-- names can change. A row is access that exists now: ending it deletes the row.
CREATE TABLE public.portal_repository_connections (
  repository_id bigint PRIMARY KEY CHECK (repository_id>0),
  owner_id bigint NOT NULL CHECK (owner_id>0),
  installation_id bigint NOT NULL CHECK (installation_id>0),
  app_id bigint NOT NULL CHECK (app_id>0),
  client_id text NOT NULL REFERENCES public.portal_workspaces(id) ON DELETE CASCADE,
  connected_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX portal_repository_connections_client_idx ON public.portal_repository_connections(client_id);
CREATE INDEX portal_repository_connections_installation_idx ON public.portal_repository_connections(installation_id);

-- The number of each message from GitHub that was handled, so that a repeated one does nothing.
CREATE TABLE public.portal_repository_messages (
  id uuid PRIMARY KEY,
  handled_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
REVOKE ALL ON public.portal_repository_connections,public.portal_repository_messages FROM PUBLIC;

-- v149 (#2166). The portal stores the operator's approved hostname on the request.
CREATE TABLE public.portal_hosted_domains (
  request_id text PRIMARY KEY,
  client_id text NOT NULL,
  domain text NOT NULL CHECK (
    octet_length(domain)<=253 AND
    domain COLLATE "C" ~ '^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?([.][a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$' AND
    domain NOT LIKE 'www.%' AND domain COLLATE "C" ~ '[.][^.]*[a-z][^.]*$'
  ),
  FOREIGN KEY (request_id,client_id) REFERENCES public.portal_requests(id,client_id) ON DELETE CASCADE
);
REVOKE ALL ON public.portal_hosted_domains FROM PUBLIC;

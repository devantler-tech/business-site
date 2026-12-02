-- ADR 0024: what a customer reads about their own project, its recorded hosting
-- periods and the tasks an operator decided are included. Both functions check
-- the caller's own membership of the project's workspace, so neither takes a
-- workspace, and portal_maintenance_authority stays the one policy for a task.
CREATE FUNCTION public.portal_client_hosting_periods(
  project text, actor_issuer text, actor_subject text, actor_incarnation uuid, listed integer
) RETURNS TABLE(state text, scope text, starts_at timestamptz, ends_at timestamptz)
LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
SELECT r.state,r.scope,r.starts_at,r.ends_at
FROM public.portal_requests q
JOIN public.portal_memberships m ON m.incarnation=actor_incarnation
  AND (m.issuer,m.subject,m.client_id,m.role)=(actor_issuer,actor_subject,q.client_id,'client') AND NOT m.revoked
JOIN public.portal_hosting_period_heads h ON (h.request_id,h.client_id)=(q.id,q.client_id)
JOIN public.portal_hosting_period_revisions r
  ON (r.request_id,r.client_id,r.period_id,r.revision)=(h.request_id,h.client_id,h.period_id,h.revision)
WHERE q.id=project AND r.ends_at>clock_timestamp()
ORDER BY r.starts_at,r.period_id
LIMIT greatest(0,least(listed,101))
$$;
REVOKE ALL ON FUNCTION public.portal_client_hosting_periods(text,text,text,uuid,integer) FROM PUBLIC;

-- As for the operator, tasks that still carry authority come first.
CREATE FUNCTION public.portal_client_maintenance_authorizations(
  project text, actor_issuer text, actor_subject text, actor_incarnation uuid, listed integer
) RETURNS TABLE(kind text, task text, state text, recorded_at timestamptz, revoked_at timestamptz)
LANGUAGE sql SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
SELECT own.kind,own.task,own.state,own.recorded_at,own.revoked_at
FROM (
  SELECT d.authorization_id,d.kind,d.task,d.recorded_at,v.recorded_at AS revoked_at,
    CASE WHEN v.recorded_at IS NULL
      THEN public.portal_maintenance_authority(q.id,q.client_id,d.period_id,d.revision,d.operator_incarnation,clock_timestamp())
      ELSE 'absent' END AS state
  FROM public.portal_memberships m
  JOIN public.portal_requests q ON q.client_id=m.client_id AND q.id=project
  JOIN public.portal_maintenance_authorizations d ON (d.request_id,d.client_id)=(q.id,q.client_id)
  LEFT JOIN public.portal_maintenance_revocations v
    ON (v.request_id,v.client_id,v.authorization_id)=(d.request_id,d.client_id,d.authorization_id)
  WHERE m.incarnation=actor_incarnation AND (m.issuer,m.subject,m.role)=(actor_issuer,actor_subject,'client') AND NOT m.revoked
) own
ORDER BY (own.state='absent'),own.recorded_at DESC,own.authorization_id
LIMIT greatest(0,least(listed,101))
$$;
REVOKE ALL ON FUNCTION public.portal_client_maintenance_authorizations(text,text,text,uuid,integer) FROM PUBLIC;

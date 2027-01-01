ALTER TABLE public.portal_work_approvals ADD COLUMN approved_delivery jsonb;
ALTER TABLE public.portal_work_approvals ADD CONSTRAINT portal_approved_delivery_shape
  CHECK (approved_delivery IS NULL OR (jsonb_typeof(approved_delivery) = 'object' AND octet_length(approved_delivery::text) <= 16384));

-- The lease binds the original approval, even after the operator chooses another one.
-- The web role does not gain access to the lease table itself.
CREATE FUNCTION public.portal_approved_delivery_record(lease_worker text, lease_fence bigint)
RETURNS jsonb LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp AS $$
  SELECT approval.approved_delivery
  FROM public.portal_current_work(lease_worker) current_work
  JOIN public.portal_work_leases lease ON lease.fence = current_work.fence
  JOIN public.portal_work_approvals approval ON (approval.id, approval.request_id, approval.client_id) =
    (lease.approval_id, lease.request_id, lease.client_id)
  WHERE current_work.fence = lease_fence
$$;

REVOKE ALL ON FUNCTION public.portal_approved_delivery_record(text,bigint) FROM PUBLIC;

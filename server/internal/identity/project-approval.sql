-- A shared offer has an original operator incarnation. Keep the 168-hour
-- timestamps and constraints for older readers and for explicit decisions.
ALTER TABLE public.portal_proposal_visibility
  ADD CONSTRAINT portal_work_share UNIQUE
    (request_id,client_id,proposal_version,event,content_hash,operator_incarnation);
ALTER TABLE public.portal_work_approvals
  ADD COLUMN shared_by uuid,
  ADD CONSTRAINT portal_work_first_share CHECK (shared_by IS NULL OR
    (shared_by=operator_incarnation AND charge_period IS NOT NULL AND expected_generation=0)),
  ADD CONSTRAINT portal_work_shared_by FOREIGN KEY
    (request_id,client_id,proposal_version,visibility_event,content_hash,shared_by)
    REFERENCES public.portal_proposal_visibility
    (request_id,client_id,proposal_version,event,content_hash,operator_incarnation);

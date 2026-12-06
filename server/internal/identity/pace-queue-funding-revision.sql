-- Keep the queue revision current when a card subscription ends or the
-- company workspace's internal funding grant changes.
CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed
    AFTER INSERT OR UPDATE OR DELETE ON public.portal_card_cancellations
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION public.portal_record_work_queue_revision();

CREATE CONSTRAINT TRIGGER portal_work_queue_revision_changed
    AFTER INSERT OR UPDATE OR DELETE ON public.portal_internal_funding_workspaces
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION public.portal_record_work_queue_revision();

ALTER TABLE portal_agent_offer_drafts ADD COLUMN review_id uuid NOT NULL DEFAULT gen_random_uuid(),
  ADD UNIQUE(request_id,client_id,request_revision,review_id);

ALTER TABLE portal_proposals ADD COLUMN agent_draft_id uuid,
  ADD CONSTRAINT portal_proposal_agent_draft_fk FOREIGN KEY(request_id,client_id,request_revision,agent_draft_id)
    REFERENCES portal_agent_offer_drafts(request_id,client_id,request_revision,review_id),
  ADD CHECK(agent_draft_id IS NULL OR catalogue_price_key IS NULL);

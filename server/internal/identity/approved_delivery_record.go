package identity

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/devantler-tech/business-site/server/internal/delivery"
	"github.com/devantler-tech/business-site/server/internal/workerapi"
	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

// LinkDeliveryProjects installs the operator's project evidence policy before serving requests.
func (s *Foundation) LinkDeliveryProjects(raw string) error {
	if s == nil || s.deliveryProjects != nil {
		return ErrDenied
	}
	projects, err := delivery.ParseProjectPolicies(raw)
	if err != nil {
		return ErrDenied
	}
	s.deliveryProjects = projects
	return nil
}

func (s *Foundation) deliveryRecordReady(ctx context.Context) bool {
	if !s.ready(ctx) || len(s.deliveryProjects) == 0 {
		return false
	}
	on, err := s.flags.BooleanValue(ctx, "portal-approved-delivery-record", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && on && ctx.Err() == nil
}

func (s *Foundation) approveDelivery(ctx context.Context, tx pgx.Tx, id, client string, input *delivery.Approval) ([]byte, error) {
	if input == nil || input.Empty() {
		return nil, nil
	}
	if !s.deliveryRecordReady(ctx) {
		return nil, ErrDenied
	}
	repository, err := readProjectRepository(ctx, tx, id, client)
	if err != nil {
		return nil, err
	}
	project, configured := s.deliveryProjects[repository]
	if !configured {
		return nil, errProposalConflict
	}
	approved, err := project.Approve(*input)
	if err != nil {
		return nil, errProposalConflict
	}
	encoded, err := json.Marshal(approved)
	if err != nil || len(encoded) > 16000 {
		return nil, errProposalConflict
	}
	return encoded, nil
}

func sameDeliveryApproval(saved []byte, input *delivery.Approval) bool {
	if len(saved) == 0 {
		return input == nil || input.Empty()
	}
	var record delivery.ApprovedRecord
	if input == nil || json.Unmarshal(saved, &record) != nil {
		return false
	}
	want := record.Acceptance
	return want.URL == input.URL && want.SummaryEN == input.SummaryEN && want.SummaryDA == input.SummaryDA &&
		slices.Equal(want.Shows, input.Shows) && slices.Equal(want.Gone, input.Gone)
}

func (s *Foundation) deliveryWorker(worker string) bool {
	if s.workers == nil {
		return false
	}
	for identity, registration := range s.workers.registrations {
		if registration.grants[workerClaimAction] && workerapi.Actor(identity.issuer, identity.subject) == worker {
			return true
		}
	}
	return false
}

func (s *Foundation) approvedDeliveryRecord(ctx context.Context, signer Principal, worker, item string, fence, event, pull int64, check workCheck) (*delivery.Record, error) {
	if check == nil || !s.deliveryRecordReady(ctx) || !s.deliveryWorker(worker) {
		return nil, ErrDenied
	}
	ctx, cancel, call, err := s.beginWork(ctx, signer, func(ctx context.Context, tx pgx.Tx) error {
		if !s.deliveryRecordReady(ctx) || !s.deliveryWorker(worker) {
			return ErrDenied
		}
		return check(ctx, tx)
	})
	if err != nil {
		return nil, err
	}
	defer cancel()
	call.worker = worker
	var approved delivery.ApprovedRecord
	lease, err := call.attempt(ctx, func(tx pgx.Tx) (*workLease, error) {
		held, err := call.readLease(ctx, tx)
		if err != nil {
			return nil, err
		}
		view := workerLeaseResponse(held)
		if view == nil || view.Item != item || view.Fence != fence || view.Event != event || view.Suggestion != nil {
			return nil, workLost
		}
		var raw []byte
		err = tx.QueryRow(ctx, `SELECT public.portal_approved_delivery_record($1,$2)`, worker, fence).Scan(&raw)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && len(raw) == 0) {
			return nil, workLost
		}
		if err != nil || json.Unmarshal(raw, &approved) != nil {
			return nil, errTriageStorage
		}
		// Use the same answer snapshot as receipt verification, including its
		// refusal when the answer feature is paused with replies on this lease.
		if err := call.readLeaseAnswers(ctx, tx, held); err != nil {
			return nil, err
		}
		return held, nil
	})
	if err != nil {
		return nil, err
	}
	if _, configured := s.deliveryProjects[lease.Repository]; !configured {
		return nil, workLost
	}
	record, err := approved.ForLease(*workerLeaseResponse(lease), worker, pull)
	if err != nil {
		return nil, workLost
	}
	return record, nil
}

package identity

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

func (s *Foundation) deliveryReady(ctx context.Context) bool {
	if s == nil || s.flags == nil {
		return false
	}
	on, err := s.flags.BooleanValue(ctx, "portal-work-delivery", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && on && s.workQueueReady(ctx) && s.projectProgressReady(ctx)
}

func (c workCall) applyDelivery(ctx context.Context, tx pgx.Tx, lease *workLease, input workRelease, proof verifiedWork, reason string) error {
	var event int64
	if err := tx.QueryRow(ctx, `SELECT public.portal_apply_delivery($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		c.worker, input.Fence, input.Key, workProofDigest(input.Proof), reason, proof.Head, proof.Reviewer, proof.Signer,
		proof.URL, proof.PageSHA256, proof.SummaryEN, proof.SummaryDA, secret()).Scan(&event); err != nil {
		return errTriageStorage
	}
	switch {
	case event < 0:
		return workChanged
	case event == 0:
		return nil // failure or exact replay
	case lease == nil:
		return workLost
	default:
		if lease.Suggestion != nil {
			if err := recordSuggestionLive(ctx, tx, lease, event, proof); err != nil {
				return err
			}
			if lease.Suggestion.Automatic {
				return enqueueWorkNotice(ctx, tx, lease.Suggestion.Project, event, "automatic")
			}
		}
		return c.queueWorkNotice(ctx, tx, lease.Request, event)
	}
}

// Read only a live, scoped candidate before fetching its signed page. No
// transaction waits on HTTPS. The write below rechecks that exact event.
func (s *Foundation) checkDeliveryPage(ctx context.Context, p Principal, id string, event int64) error {
	client, err := s.requestClient(ctx, p)
	if err != nil {
		return err
	}
	var proof verifiedWork
	err = s.pool.QueryRow(ctx, `SELECT url,page_hash,signer FROM public.portal_delivery_history()
 WHERE request_id=$1 AND client_id=$2 AND event=$3 AND class='project' AND state='waiting' AND reason=''`,
		id, client, event).Scan(&proof.URL, &proof.PageSHA256, &proof.Signer)
	if errors.Is(err, pgx.ErrNoRows) {
		return errAnswerOutdated
	}
	if err != nil {
		return errTriageStorage
	}
	if !s.workStillLive(ctx, proof) {
		return errAnswerOutdated
	}
	return nil
}

// A form only names the event. The lease behind that exact delivery
// decides which switches apply. Read it under the request lock.
type deliveryDecision struct {
	workResponseScope
	state    string
	revision int64
}

type workResponseScope struct {
	class    workClass
	task     *string
	reviewed bool
}

func (d workResponseScope) enabled(ctx context.Context, s *Foundation) bool {
	return s.workClassReady(ctx, d.class) && (!d.reviewed || s.workReviewReady(ctx))
}

const reviewedResponse = `(d.class='maintenance' AND d.task IS NULL OR d.class='pace' AND EXISTS (
 SELECT 1 FROM portal_requests f JOIN portal_orders o ON (o.id,o.client_id)=(f.project_order_id,f.client_id)
 WHERE f.id=d.request_id AND o.service_content_format IS NOT NULL))`

func readDeliveryDecision(ctx context.Context, tx pgx.Tx, id, client string, event int64, stale error) (deliveryDecision, error) {
	var d deliveryDecision
	err := tx.QueryRow(ctx, `SELECT d.class,d.task,d.state,r.revision,`+reviewedResponse+`
 FROM public.portal_delivery_history() d CROSS JOIN portal_work_queue_revision r
 WHERE r.singleton AND d.request_id=$1 AND d.client_id=$2 AND d.event=$3 AND d.state<>'changed'`, id, client, event).
		Scan(&d.class, &d.task, &d.state, &d.revision, &d.reviewed)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, stale
	}
	if err != nil {
		return d, errTriageStorage
	}
	return d, nil
}

func (d deliveryDecision) allowed(ctx context.Context, s *Foundation) bool {
	return s.deliveryReady(ctx) && d.enabled(ctx, s)
}

func (s *Foundation) answerDelivery(ctx context.Context, p Principal, id string, event int64, feedback projectFeedback, check workResponseCheck) error {
	if !s.deliveryReady(ctx) {
		return ErrDenied
	}
	confirm := feedback.Answer == "works"
	if confirm {
		if err := s.checkDeliveryPage(ctx, p, id, event); err != nil {
			return err
		}
	} else if feedback.Answer != "problem" || !validRequestText(feedback.Details, 1000, true) {
		return errAnswerInvalid
	}
	tx, client, viewer, err := s.beginClientServiceRequest(ctx, p, id, s.deliveryReady)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	d, err := readDeliveryDecision(ctx, tx, id, client, event, errAnswerOutdated)
	if err != nil {
		return err
	}
	ready := func(ctx context.Context) bool { return d.allowed(ctx, s) }
	if !ready(ctx) {
		return ErrDenied
	}
	var authority workEligibilityItem
	var deadline time.Time
	if confirm {
		if d.class != workProject {
			return ErrDenied
		}
		if _, err := tx.Exec(ctx, `SELECT public.portal_lock_project_workspace($1,$2)`, id, client); err != nil {
			return errTriageStorage
		}
		authority, deadline, err = inspectWorkEligibility(ctx, tx, id, client, &viewer, s.projectApprover())
		if err != nil {
			return err
		}
		if authority.State != eligibilityEligible {
			return errAnswerOutdated
		}
	}
	var result string
	if err := tx.QueryRow(ctx, `SELECT public.portal_answer_delivery($1,$2,$3,$4,$5::uuid,$6,$7,$8,$9,NULLIF($10,''),$11,$12)`,
		id, client, viewer.Issuer, viewer.Subject, viewer.Incarnation, event, secret(), feedback.Answer, feedback.Details,
		authority.Approval, authority.Generation, d.revision).Scan(&result); err != nil {
		return errTriageStorage
	}
	if result != "recorded" {
		return s.finishCustomerAnswer(ctx, p, tx, client, result, check)
	}
	if !confirm {
		return s.finishWorkResponse(ctx, p, tx, ready, time.Time{}, client, check)
	}
	// Read after recording the existing handoff and "works" feedback.
	order, err := readOrderTx(ctx, tx, id, client)
	if err != nil {
		return err
	}
	if !order.Approved || order.Completed != nil {
		return errProposalConflict
	}
	confirmReady := func(ctx context.Context) bool {
		return ready(ctx) && s.collectionReady(ctx, order.Collection)
	}
	return s.finishOrderWork(ctx, tx, order, "urn:portal:delivery", viewer.Incarnation, false, func() error {
		return s.finishWorkResponse(ctx, p, tx, confirmReady, deadline, client, check)
	})
}

// Human overrides use the existing membership and latest-event check. The
// order's legal completion remains final. Its existing manual controls apply.
func (s *Foundation) decideDelivery(ctx context.Context, p Principal, id string, event int64, action string, check workResponseCheck) error {
	ready := func(ctx context.Context) bool { return s.deliveryReady(ctx) && s.triageReady(ctx) }
	review, err := s.beginWorkReview(ctx, p, id, ready)
	if err != nil {
		return err
	}
	defer review.close()
	d, err := readDeliveryDecision(review.ctx, review.tx, id, review.client, event, errProposalConflict)
	if err != nil {
		return err
	}
	canDecide := func(ctx context.Context) bool { return d.allowed(ctx, s) && s.triageReady(ctx) }
	if !canDecide(review.ctx) {
		return ErrDenied
	}
	kind := "resumed"
	switch {
	case action == "finish" && d.class != workProject && d.state != "finished":
		kind = "finished"
	case action == "reopen" && (d.class != workProject || d.state != "finished"):
	default:
		return errProposalConflict
	}
	return s.decideHeldWork(review, p, id, d.task, event, kind, canDecide, check)
}

func (s *Foundation) decideHeldWork(review *workReview, p Principal, reviewID string, task *string, event int64, kind string, ready func(context.Context) bool, check workResponseCheck) error {
	actor := review.viewer
	var word string
	if err := review.tx.QueryRow(review.ctx, `SELECT public.portal_record_work_event($1,$2,$3,$4,$5::uuid,$6,$7,$8,NULL,NULL)`,
		reviewID, task, actor.Issuer, actor.Subject, actor.Incarnation, event, secret(), kind).Scan(&word); err != nil {
		return errTriageStorage
	}
	if word != "recorded" {
		return errProposalConflict
	}
	return s.finishWorkResponse(review.ctx, p, review.tx, ready, time.Time{}, actor.Client, check)
}

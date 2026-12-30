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
	var revision int64
	if err := tx.QueryRow(ctx, `SELECT revision FROM portal_work_queue_revision WHERE singleton`).Scan(&revision); err != nil {
		return errTriageStorage
	}
	var authority workEligibilityItem
	var deadline time.Time
	if confirm {
		if !s.workClassReady(ctx, workProject) {
			return ErrDenied
		}
		if err := lockWorkspace(ctx, tx, client); err != nil {
			return errTriageStorage
		}
		authority, deadline, err = inspectWorkEligibility(ctx, tx, id, client, &viewer)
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
		authority.Approval, authority.Generation, revision).Scan(&result); err != nil {
		return errTriageStorage
	}
	if result != "recorded" {
		return s.finishCustomerAnswer(ctx, p, tx, client, result, check)
	}
	if !confirm {
		return s.finishWorkResponse(ctx, p, tx, s.deliveryReady, time.Time{}, client, check)
	}
	// Read after recording the existing handoff and "works" feedback.
	order, err := readOrderTx(ctx, tx, id, client)
	if err != nil {
		return err
	}
	if !order.Approved || order.Completed != nil || order.End != nil {
		return errProposalConflict
	}
	ready := func(ctx context.Context) bool {
		return s.deliveryReady(ctx) && s.workClassReady(ctx, workProject) && s.collectionReady(ctx, order.Collection)
	}
	return s.finishOrderWork(ctx, tx, order, "urn:portal:delivery", viewer.Incarnation, false, func() error {
		return s.finishWorkResponse(ctx, p, tx, ready, deadline, client, check)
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
	var task *string
	var class, state string
	err = review.tx.QueryRow(review.ctx, `SELECT task,class,state FROM public.portal_delivery_history()
 WHERE request_id=$1 AND client_id=$2 AND event=$3 AND state<>'changed'`, id, review.client, event).Scan(&task, &class, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		return errProposalConflict
	}
	if err != nil {
		return errTriageStorage
	}
	kind := "resumed"
	switch {
	case action == "finish" && class != "project" && state != "finished":
		kind = "finished"
	case action == "reopen" && (class != "project" || state != "finished"):
	default:
		return errProposalConflict
	}
	return s.decideHeldWork(review, p, id, task, event, kind, ready, check)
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

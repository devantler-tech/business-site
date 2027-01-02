package identity

import (
	"context"
	"net/http"
)

// The original verified handoff, including a partial delivery after
// withdrawal, did not imply a final decision on the order.
type deliveryCompletion struct {
	Order string
	Final bool
}

func parseDeliveryCompletion(r *http.Request) (deliveryCompletion, bool) {
	order := r.PostForm.Get("order")
	if !r.PostForm.Has("order") {
		return deliveryCompletion{}, !r.PostForm.Has("final_decision")
	}
	final := r.PostForm.Get("final_decision")
	if !opaqueRequestID.MatchString(order) || r.PostForm.Has("final_decision") && final != "yes" {
		return deliveryCompletion{}, false
	}
	if r.PostForm.Get("outcome") == "partial" {
		return deliveryCompletion{}, true
	}
	return deliveryCompletion{Order: order, Final: final == "yes"}, true
}

// Reuse the locked request and operator session of the handoff. The final
// decision, delivery, private note and emails must all commit or all roll back.
func (s *Foundation) recordDeliveryCompletion(review *workReview, p Principal, id string, completion deliveryCompletion) (func(context.Context) bool, error) {
	if completion.Order == "" {
		return nil, nil
	}
	ctx, tx := review.ctx, review.tx
	if !s.proposalsReady(ctx) || !s.portalOrdersReady(ctx) {
		return nil, ErrDenied
	}
	o, err := readOrderTx(ctx, tx, id, review.client)
	if err != nil {
		return nil, err
	}
	ready := s.orderReady
	if o.Collection == "internal" {
		ready = s.internalOrderingReady
	}
	if !ready(ctx) {
		return nil, ErrDenied
	}
	if o.ID != completion.Order || !o.acceptsDelivery(completion.Final) {
		return nil, errProposalConflict
	}
	if _, err = tx.Exec(ctx, recordOrderCompletion, o.ID, p.issuer, p.subject); err != nil {
		return nil, errTriageStorage
	}
	return ready, nil
}

func (p triagePageData) CanDeliver() bool {
	return p.Order != nil && (p.Progress.Confirmable != nil || p.Order.Completed == nil && p.Order.Completable())
}

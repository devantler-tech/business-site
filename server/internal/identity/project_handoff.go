package identity

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

// cspell:words overtaget

type projectHandoff struct {
	Outcome   string
	At        time.Time
	Event     int64
	TakenOver bool // the application already ran, so we took it over instead
}

func (d projectHandoff) Label(lang string) string {
	if d.TakenOver {
		if lang == "da" {
			return "Overtaget af Devantler Tech"
		}
		return "Taken over by Devantler Tech"
	}
	if d.Outcome == "partial" {
		if lang == "da" {
			return "En del af arbejdet er leveret"
		}
		return "Part of the work was delivered"
	}
	if lang == "da" {
		return "Leveret til dig"
	}
	return "Delivered to you"
}

func (d projectHandoff) Date(lang string) string {
	return (projectProgressUpdate{At: d.At}).Date(lang)
}

type projectHandoffCandidate struct {
	Key, Reference string
	Ready, Seen    int64
	Closeout       bool
	Withdrawn      bool
}

func readProjectHandoffCandidate(review *workReview, id string) (*projectHandoffCandidate, error) {
	var candidate projectHandoffCandidate
	actor := review.viewer
	err := review.tx.QueryRow(review.ctx, `SELECT ready_event,seen_event,reference
 FROM public.portal_project_handoff_candidate($1,$2,$3,$4,$5::uuid)`,
		id, review.client, actor.Issuer, actor.Subject, actor.Incarnation).Scan(&candidate.Ready, &candidate.Seen, &candidate.Reference)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, errTriageStorage
	}
	candidate.Key = secret()
	return &candidate, nil
}

type projectHandoffInput struct {
	Completion   deliveryCompletion
	Key, Outcome string
	Ready, Seen  int64
}

func parseProjectHandoff(r *http.Request) (projectHandoffInput, bool) {
	if !onlyFields(r, "handoff_key", "ready_event", "seen_event", "outcome", "order", "final_decision") {
		return projectHandoffInput{}, false
	}
	completion, valid := parseDeliveryCompletion(r)
	key, outcome := r.PostForm.Get("handoff_key"), r.PostForm.Get("outcome")
	ready, readyErr := strconv.ParseInt(r.PostForm.Get("ready_event"), 10, 64)
	seen, seenErr := strconv.ParseInt(r.PostForm.Get("seen_event"), 10, 64)
	return projectHandoffInput{Key: key, Outcome: outcome, Ready: ready, Seen: seen, Completion: completion},
		valid && opaqueRequestID.MatchString(key) && (outcome == "complete" || outcome == "partial") &&
			readyErr == nil && seenErr == nil && ready > 0 && seen >= 0
}

func (s *Foundation) reviewInvitationQueueReady(ctx context.Context) bool {
	if !s.reviewInvitationPreferencesReady(ctx) {
		return false
	}
	on, err := s.flags.BooleanValue(ctx, "portal-review-invitations", false, openfeature.NewEvaluationContext("", nil))
	return on && err == nil && s.reviewInvitationPreferencesReady(ctx)
}

// beginProjectDelivery holds the workspace until the delivery is stored. A deletion of
// the workspace then sees the delivery, and that its code has not been collected.
func (s *Foundation) beginProjectDelivery(ctx context.Context, p Principal, id string) (*workReview, error) {
	review, err := s.beginProjectProgress(ctx, p, id)
	if err != nil {
		return nil, err
	}
	if _, err := review.tx.Exec(review.ctx, `SELECT public.portal_lock_project_workspace($1,$2)`, id, review.client); err != nil {
		review.close()
		return nil, errTriageStorage
	}
	return review, nil
}

func (s *Foundation) confirmProjectHandoff(ctx context.Context, p Principal, id string, input projectHandoffInput, check workResponseCheck) error {
	review, err := s.beginProjectDelivery(ctx, p, id)
	if err != nil {
		return err
	}
	defer review.close()
	actor := review.viewer
	query := `SELECT public.portal_confirm_project_handoff($1,$2,$3,$4,$5::uuid,$6,$7,$8,$9)`
	takenOver, err := projectTakenOver(review.ctx, review.tx, id, review.client)
	if err != nil {
		return err
	}
	queueReview := !takenOver && s.reviewInvitationQueueReady(review.ctx)
	if queueReview {
		query = `SELECT public.portal_confirm_handoff_and_queue_review($1,$2,$3,$4,$5::uuid,$6,$7,$8,$9)`
	}
	var result string
	if err := review.tx.QueryRow(review.ctx, query,
		id, review.client, actor.Issuer, actor.Subject, actor.Incarnation, input.Ready, input.Seen, input.Key, input.Outcome).Scan(&result); err != nil {
		return errTriageStorage
	}
	return s.finishProjectDelivery(review, p, id, deliveryMail(input.Outcome, takenOver), queueReview, result, input.Completion, check)
}

func (s *Foundation) finishProjectDelivery(review *workReview, p Principal, id, mail string, queueReview bool, result string, completion deliveryCompletion, check workResponseCheck) error {
	switch result {
	case "recorded":
		readyForOrder, err := s.recordDeliveryCompletion(review, p, id, completion)
		if err != nil {
			return err
		}
		if err := s.queueProgressMail(review.ctx, review.tx, id, mail, deliveryMailEvent); err != nil {
			return err
		}
		ready := func(ctx context.Context) bool {
			return s.operatorProjectProgressReady(ctx) && (!queueReview || s.reviewInvitationQueueReady(ctx)) && (readyForOrder == nil || readyForOrder(ctx))
		}
		err = s.finishWorkResponse(review.ctx, p, review.tx, ready, time.Time{}, review.viewer.Client, check)
		if err == nil && readyForOrder != nil {
			s.startCompletedPace(review.ctx, completion.Order)
		}
		return err
	case "missing", "denied":
		return ErrDenied
	case "conflict":
		return errProposalConflict
	default:
		return errTriageStorage
	}
}

// deliveryMail is the kind of email about a delivery. There is none about an
// application that already ran before the customer ordered.
func deliveryMail(outcome string, takenOver bool) string {
	if takenOver {
		return ""
	}
	return outcome
}

func (b *browser) submitProjectHandoff(w http.ResponseWriter, r *http.Request) {
	runProjectProgressAction(b, w, r, parseProjectHandoff, b.foundation.confirmProjectHandoff)
}

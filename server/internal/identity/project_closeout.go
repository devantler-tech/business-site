package identity

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

func readProjectCloseoutCandidate(review *workReview, id string) (*projectHandoffCandidate, error) {
	candidate := projectHandoffCandidate{Closeout: true}
	actor := review.viewer
	err := review.tx.QueryRow(review.ctx, `SELECT seen_event,withdrawn
 FROM public.portal_project_closeout_candidate($1,$2,$3,$4,$5::uuid)`,
		id, review.client, actor.Issuer, actor.Subject, actor.Incarnation).Scan(&candidate.Seen, &candidate.Withdrawn)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, errTriageStorage
	}
	candidate.Key = secret()
	return &candidate, nil
}

type projectCloseoutInput struct {
	Key, Outcome, Evidence string
	Seen                   int64
}

func parseProjectCloseout(r *http.Request) (projectCloseoutInput, bool) {
	var input projectCloseoutInput
	if r.ParseForm() != nil {
		return input, false
	}
	for name, values := range r.PostForm {
		if len(values) != 1 {
			return input, false
		}
		switch name {
		case "csrf_token", "lang", "handoff_key", "seen_event", "outcome", "delivery_evidence":
		default:
			return input, false
		}
	}
	input.Key = r.PostForm.Get("handoff_key")
	input.Outcome = r.PostForm.Get("outcome")
	input.Evidence = strings.TrimSpace(r.PostForm.Get("delivery_evidence"))
	seen, err := strconv.ParseInt(r.PostForm.Get("seen_event"), 10, 64)
	input.Seen = seen
	return input, err == nil && seen >= 0 && opaqueRequestID.MatchString(input.Key) &&
		(input.Outcome == "complete" || input.Outcome == "partial") &&
		input.Evidence != "" && utf8.ValidString(input.Evidence) && utf8.RuneCountInString(input.Evidence) <= 500
}

func (s *Foundation) recordProjectCloseout(ctx context.Context, p Principal, id string, input projectCloseoutInput, check workResponseCheck) error {
	review, err := s.beginProjectDelivery(ctx, p, id)
	if err != nil {
		return err
	}
	defer review.close()
	actor := review.viewer
	takenOver, err := projectTakenOver(review.ctx, review.tx, id, review.client)
	if err != nil {
		return err
	}
	queueReview := !takenOver && s.reviewInvitationQueueReady(review.ctx)
	const query = `SELECT public.portal_record_project_closeout($1,$2,$3,$4,$5::uuid,$6,$7,$8,$9,$10)`
	var result string
	if err := review.tx.QueryRow(review.ctx, query, id, review.client, actor.Issuer, actor.Subject, actor.Incarnation,
		input.Seen, input.Key, input.Outcome, input.Evidence, queueReview).Scan(&result); err != nil {
		return errTriageStorage
	}
	return s.finishProjectDelivery(review, p, id, deliveryMail(input.Outcome, takenOver), queueReview, result, check)
}

func (b *browser) submitProjectCloseout(w http.ResponseWriter, r *http.Request) {
	runProjectProgressAction(b, w, r, parseProjectCloseout, b.foundation.recordProjectCloseout)
}

package identity

import (
	"context"
	"net/http"
	"time"
)

// feedbackFilter shows the requests whose customer had a problem or a question after a
// delivery, until the operator has dealt with it.
const feedbackFilter = "feedback"

const openProjectFeedback = `EXISTS(SELECT 1 FROM portal_project_feedback f WHERE (f.request_id,f.client_id)=(q.id,q.client_id)
 AND f.outcome<>'works' AND NOT EXISTS(SELECT 1 FROM portal_feedback_follow_ups u WHERE (u.request_id,u.client_id)=(f.request_id,f.client_id)))`

// Open reports that the customer waits for an answer.
func (f projectFeedback) Open() bool { return f.Answer != "works" && f.Handled == nil }

// HandledDate is the day the operator dealt with the answer.
func (f projectFeedback) HandledDate(lang string) string {
	return (projectProgressUpdate{At: *f.Handled}).Date(lang)
}

func parseFeedbackHandled(r *http.Request) (struct{}, bool) {
	if r.ParseForm() != nil {
		return struct{}{}, false
	}
	for name, values := range r.PostForm {
		if len(values) != 1 || name != "csrf_token" && name != "lang" {
			return struct{}{}, false
		}
	}
	return struct{}{}, true
}

// handleProjectFeedback records once that the operator has dealt with the customer's answer.
func (s *Foundation) handleProjectFeedback(ctx context.Context, p Principal, id string, _ struct{}, check workResponseCheck) error {
	review, err := s.beginProjectProgress(ctx, p, id)
	if err != nil {
		return err
	}
	defer review.close()
	tag, err := review.tx.Exec(review.ctx, `INSERT INTO portal_feedback_follow_ups(request_id,client_id,operator_issuer,operator_subject)
 SELECT request_id,client_id,$3,$4 FROM portal_project_feedback WHERE (request_id,client_id)=($1,$2) AND outcome<>'works'
 ON CONFLICT DO NOTHING`, id, review.client, p.issuer, p.subject)
	if err != nil {
		return errTriageStorage
	}
	if tag.RowsAffected() == 0 {
		var handled bool
		if err := review.tx.QueryRow(review.ctx, `SELECT EXISTS(SELECT 1 FROM portal_feedback_follow_ups WHERE (request_id,client_id)=($1,$2))`, id, review.client).Scan(&handled); err != nil {
			return errTriageStorage
		}
		if !handled {
			return errProposalConflict
		}
	}
	return s.finishWorkResponse(review.ctx, p, review.tx, s.operatorProjectProgressReady, time.Time{}, review.viewer.Client, check)
}

func (b *browser) submitFeedbackHandled(w http.ResponseWriter, r *http.Request) {
	runProjectProgressAction(b, w, r, parseFeedbackHandled, b.foundation.handleProjectFeedback)
}

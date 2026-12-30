package identity

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
)

// Stage is the status that an answer belongs to. An answer to a delivery has none.
func (answer projectFeedbackAnswer) Stage() projectProgressStage {
	switch answer {
	case "answer":
		return progressAwaitInput
	case "looks-right", "change":
		return progressReadyReview
	}
	return ""
}

// AnswerChoices are the answers to a review. A question is answered with a text.
func (s projectProgressStage) AnswerChoices() []projectFeedbackAnswer {
	if s != progressReadyReview {
		return nil
	}
	return []projectFeedbackAnswer{"looks-right", "change"}
}

// awaitsAnswer says that the customer can answer the newest status. Each status takes
// one answer.
func (p projectProgressPage) awaitsAnswer() bool {
	return p.open && len(p.Updates) > 0 && p.Updates[0].Answer == nil && p.Updates[0].Stage != progressInProgress
}

// Answered says that the customer answered the newest status, so its text stays as it was.
func (p projectProgressPage) Answered() bool {
	return len(p.Updates) > 0 && p.Updates[0].Answer != nil
}

// progressAnswer is an answer to the status Revision, of which the customer saw the text
// in version Note.
type progressAnswer struct {
	Revision, Note int64
	projectFeedback
}

func parseProgressAnswer(r *http.Request) (progressAnswer, bool) {
	var input progressAnswer
	var valid bool
	input.projectFeedback, valid = parseCustomerAnswer(r, map[string]*int64{"expected_revision": &input.Revision, "expected_note": &input.Note})
	return input, valid && input.Answer.Stage() != "" && (input.Answer == "looks-right" || input.Details != "")
}

// recordProgressAnswer saves the answer when the customer saw the newest status and its
// newest text. The request is locked, so nobody changes them meanwhile.
func (s *Foundation) recordProgressAnswer(ctx context.Context, p Principal, id string, input progressAnswer, check workResponseCheck) error {
	tx, client, _, err := s.beginClientServiceRequest(ctx, p, id, s.projectProgressReady)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	if _, err := tx.Exec(ctx, `INSERT INTO portal_project_progress_answers (request_id,client_id,revision,note_version,outcome,details)
SELECT $1,$2,latest.revision,$4,$6,$7
FROM (SELECT revision,stage FROM portal_project_progress WHERE (request_id,client_id)=($1,$2) ORDER BY revision DESC LIMIT 1) latest
WHERE (latest.revision,latest.stage)=($3,$5)
 AND COALESCE((SELECT max(version) FROM portal_project_progress_notes WHERE (request_id,client_id,revision)=($1,$2,latest.revision)),0)=$4
 AND `+projectProgressOpen+`
ON CONFLICT DO NOTHING`, id, client, input.Revision, input.Note, input.Answer.Stage(), input.Answer, input.Details); err != nil {
		return errTriageStorage
	}
	var same bool
	err = tx.QueryRow(ctx, `SELECT (note_version,outcome,details)=($4,$5,$6) FROM portal_project_progress_answers
 WHERE (request_id,client_id,revision)=($1,$2,$3)`, id, client, input.Revision, input.Note, input.Answer, input.Details).Scan(&same)
	result := "conflict"
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		result = "outdated"
	case err != nil:
		return errTriageStorage
	case same:
		result = "recorded"
	}
	return s.finishCustomerAnswer(ctx, p, tx, client, result, check)
}

func (b *browser) submitProgressAnswer(w http.ResponseWriter, r *http.Request) {
	// The browser already parsed the CSRF-protected form. Keep one answer
	// route. Each parser rejects mixed forms and repeated event fields.
	if r.PostForm.Has("suggestion_event") {
		b.submitWorkResponse("client", "suggestion")(w, r)
		return
	}
	if r.PostForm.Has("delivery_event") && r.PostForm.Has("question_event") {
		b.render(w, r, http.StatusBadRequest, "error", "", "")
		return
	}
	if r.PostForm.Has("delivery_event") {
		b.submitWorkResponse("client", "delivery")(w, r)
		return
	}
	if r.PostForm.Has("question_event") {
		b.submitWorkResponse("client", "question")(w, r)
		return
	}
	b.submitCustomerAnswer(w, r, "progress-answer", "#project-progress", func(ctx context.Context, p Principal, id string, check workResponseCheck) error {
		input, valid := parseProgressAnswer(r)
		if !valid {
			return errAnswerInvalid
		}
		return b.foundation.recordProgressAnswer(ctx, p, id, input, check)
	})
}

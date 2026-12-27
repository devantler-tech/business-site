package identity

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

type projectFeedbackAnswer string

func (answer projectFeedbackAnswer) Label(lang string) string {
	switch answer {
	case "works":
		if lang == "da" {
			return "Det virker"
		}
		return "It works"
	case "problem":
		if lang == "da" {
			return "Der er et problem"
		}
		return "There is a problem"
	case "question":
		if lang == "da" {
			return "Jeg har et spørgsmål"
		}
		return "I have a question"
	}
	return ""
}

type projectFeedback struct {
	Answer  projectFeedbackAnswer
	Details string
	At      time.Time
	Handled *time.Time // the operator has dealt with a problem or a question
}

func (f projectFeedback) Date(lang string) string {
	return (projectProgressUpdate{At: f.At}).Date(lang)
}

func (projectProgressPage) FeedbackChoices() [3]projectFeedbackAnswer {
	return [3]projectFeedbackAnswer{"works", "problem", "question"}
}

func parseProjectFeedback(r *http.Request) (int64, projectFeedback, bool) {
	if r.ParseForm() != nil {
		return 0, projectFeedback{}, false
	}
	for field, values := range r.PostForm {
		switch field {
		case "csrf_token", "lang", "handoff_event", "outcome", "details":
			if len(values) != 1 {
				return 0, projectFeedback{}, false
			}
		default:
			return 0, projectFeedback{}, false
		}
	}
	event, err := strconv.ParseInt(r.PostForm.Get("handoff_event"), 10, 64)
	details := strings.TrimSpace(r.PostForm.Get("details"))
	feedback := projectFeedback{Answer: projectFeedbackAnswer(r.PostForm.Get("outcome")), Details: details}
	valid := err == nil && event > 0 && feedback.Answer.Label("en") != "" &&
		utf8.ValidString(details) && utf8.RuneCountInString(details) <= 1000 && !strings.ContainsRune(details, 0) &&
		(feedback.Answer == "works" || details != "")
	return event, feedback, valid
}

func (s *Foundation) recordProjectFeedback(ctx context.Context, p Principal, id string, event int64, feedback projectFeedback, check workResponseCheck) error {
	tx, client, actor, err := s.beginClientServiceRequest(ctx, p, id, s.projectProgressReady)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	var result string
	if err := tx.QueryRow(ctx, `SELECT public.portal_record_project_feedback($1,$2,$3,$4,$5::uuid,$6,$7,$8)`,
		id, client, actor.Issuer, actor.Subject, actor.Incarnation, event, feedback.Answer, feedback.Details).Scan(&result); err != nil {
		return errTriageStorage
	}
	switch result {
	case "recorded":
		return s.finishWorkResponse(ctx, p, tx, s.projectProgressReady, time.Time{}, client, check)
	case "missing":
		return pgx.ErrNoRows
	case "denied":
		return ErrDenied
	case "conflict":
		if check != nil {
			if err := check(ctx, tx, client); err != nil {
				return err
			}
		}
		return errProposalConflict
	default:
		return errTriageStorage
	}
}

func (b *browser) submitProjectFeedback(w http.ResponseWriter, r *http.Request) {
	ctx, cancel, p, check, ok := b.captureProposalResponse(r, "client")
	defer cancel()
	if !ok {
		b.triageError(w, r, ErrDenied)
		return
	}
	if !b.foundation.projectProgressReady(ctx) {
		http.NotFound(w, r)
		return
	}
	id := r.PathValue("id")
	if !opaqueRequestID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	event, feedback, valid := parseProjectFeedback(r)
	if !valid {
		page := b.data(r, "project-feedback-invalid", "", "")
		page.RequestID = id
		page.Title = "Check your feedback"
		if page.Lang == "da" {
			page.Title = "Kontrollér din feedback"
		}
		b.renderPortalPage(w, http.StatusBadRequest, page)
		return
	}
	err := b.foundation.recordProjectFeedback(ctx, p, id, event, feedback, check)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if errors.Is(err, errProposalConflict) {
		page := b.data(r, "project-feedback-conflict", "", "")
		page.RequestID = id
		page.Title = "Feedback already recorded"
		if page.Lang == "da" {
			page.Title = "Feedback er allerede modtaget"
		}
		b.renderPortalPage(w, http.StatusConflict, page)
		return
	}
	if err != nil {
		b.triageError(w, r, err)
		return
	}
	http.Redirect(w, r, b.visible("/portal/requests/"+id)+"?lang="+language(r)+"#project-feedback", http.StatusSeeOther)
}

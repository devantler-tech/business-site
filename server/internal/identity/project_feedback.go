package identity

// cspell:words rigtigt rettes svaret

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

// projectFeedbackAnswer is an answer to a delivery or to a status. The answer to a
// question is only a text, so it has no label.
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
	case "looks-right":
		if lang == "da" {
			return "Det ser rigtigt ud"
		}
		return "It looks right"
	case "change":
		if lang == "da" {
			return "Noget skal rettes"
		}
		return "Please change something"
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

// parseCustomerAnswer reads an answer, and the numbers that name what the customer saw.
func parseCustomerAnswer(r *http.Request, seen map[string]*int64) (projectFeedback, bool) {
	if r.ParseForm() != nil {
		return projectFeedback{}, false
	}
	for field, values := range r.PostForm {
		switch field {
		case "csrf_token", "lang", "outcome", "details":
		default:
			if seen[field] == nil {
				return projectFeedback{}, false
			}
		}
		if len(values) != 1 {
			return projectFeedback{}, false
		}
	}
	for field, number := range seen {
		var err error
		if *number, err = strconv.ParseInt(r.PostForm.Get(field), 10, 64); err != nil || *number < 0 {
			return projectFeedback{}, false
		}
	}
	details := strings.TrimSpace(strings.ReplaceAll(r.PostForm.Get("details"), "\r\n", "\n"))
	return projectFeedback{Answer: projectFeedbackAnswer(r.PostForm.Get("outcome")), Details: details},
		utf8.ValidString(details) && utf8.RuneCountInString(details) <= 1000 && !strings.ContainsRune(details, 0)
}

func parseProjectFeedback(r *http.Request) (int64, projectFeedback, bool) {
	var event int64
	feedback, valid := parseCustomerAnswer(r, map[string]*int64{"handoff_event": &event})
	return event, feedback, valid && event > 0 && feedback.Answer.Stage() == "" && feedback.Answer.Label("en") != "" &&
		(feedback.Answer == "works" || feedback.Details != "")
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
	return s.finishCustomerAnswer(ctx, p, tx, client, result, check)
}

// finishCustomerAnswer commits a recorded answer, or says why there is none.
func (s *Foundation) finishCustomerAnswer(ctx context.Context, p Principal, tx pgx.Tx, client, result string, check workResponseCheck) error {
	var refusal error
	switch result {
	case "recorded":
		return s.finishWorkResponse(ctx, p, tx, s.projectProgressReady, time.Time{}, client, check)
	case "missing":
		return pgx.ErrNoRows
	case "denied":
		return ErrDenied
	case "conflict":
		refusal = errProposalConflict
	case "outdated":
		refusal = errAnswerOutdated
	default:
		return errTriageStorage
	}
	if check != nil {
		if err := check(ctx, tx, client); err != nil {
			return err
		}
	}
	return refusal
}

var (
	errAnswerInvalid = errors.New("the answer is incomplete")
	// errAnswerOutdated refuses an answer to something else than the project shows now.
	errAnswerOutdated = errors.New("the project changed since the customer opened it")
)

// customerAnswerTitles are the titles of the pages that say why an answer was not
// saved, in English and Danish.
var customerAnswerTitles = map[string][2]string{
	"project-feedback-invalid":  {"Check your feedback", "Kontrollér din feedback"},
	"project-feedback-conflict": {"Feedback already recorded", "Feedback er allerede modtaget"},
	"progress-answer-invalid":   {"Check your answer", "Kontrollér dit svar"},
	"progress-answer-conflict":  {"You have already answered", "Du har allerede svaret"},
	"progress-answer-outdated":  {"Your answer was not sent", "Dit svar blev ikke sendt"},
}

// submitCustomerAnswer saves an answer and returns to its section of the project's page.
func (b *browser) submitCustomerAnswer(w http.ResponseWriter, r *http.Request, kind, section string, save func(context.Context, Principal, string, workResponseCheck) error) {
	ctx, cancel, p, check, ok := b.captureProposalResponse(r, "client")
	defer cancel()
	if !ok {
		b.triageError(w, r, ErrDenied)
		return
	}
	id := r.PathValue("id")
	if !b.foundation.projectProgressReady(ctx) || !opaqueRequestID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	refuse := func(status int, reason string) {
		page := b.data(r, kind+reason, "", "")
		page.RequestID = id
		page.Title = customerAnswerTitles[page.Kind][0]
		if page.Lang == "da" {
			page.Title = customerAnswerTitles[page.Kind][1]
		}
		page.UnsentTexts = b.unsentTexts(r)
		b.renderPortalPage(w, status, page)
	}
	err := save(ctx, p, id, check)
	switch {
	case err == nil:
		http.Redirect(w, r, b.visible("/portal/requests/"+id)+"?lang="+language(r)+section, http.StatusSeeOther)
	case errors.Is(err, pgx.ErrNoRows):
		http.NotFound(w, r)
	case errors.Is(err, errAnswerInvalid):
		refuse(http.StatusBadRequest, "-invalid")
	case errors.Is(err, errProposalConflict):
		refuse(http.StatusConflict, "-conflict")
	case errors.Is(err, errAnswerOutdated):
		refuse(http.StatusConflict, "-outdated")
	default:
		b.triageError(w, r, err)
	}
}

func (b *browser) submitProjectFeedback(w http.ResponseWriter, r *http.Request) {
	b.submitCustomerAnswer(w, r, "project-feedback", "#project-feedback", func(ctx context.Context, p Principal, id string, check workResponseCheck) error {
		event, feedback, valid := parseProjectFeedback(r)
		if !valid {
			return errAnswerInvalid
		}
		return b.foundation.recordProjectFeedback(ctx, p, id, event, feedback, check)
	})
}

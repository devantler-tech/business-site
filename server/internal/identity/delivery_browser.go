package identity

// cspell:words dokumentationen offentliggjorte gammel bestået ønskede ændring uafhængig gennemgang ændringen udgivet bekræftet

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
)

// A customer sees only a verified change on the request they opened.
// The operator also sees why work stopped and the customer's problem report.
type deliveryView struct {
	Request, Title, Class, State, Reason, Summary, URL, Details string
	Event                                                       int64
	Confirmed                                                   bool
}

func (d deliveryView) Explanation(lang string) string {
	messages := map[string][2]string{
		"missing":    {"No evidence was supplied.", "Der mangler dokumentation."},
		"unreadable": {"The evidence could not be verified.", "Dokumentationen kunne ikke bekræftes."},
		"stale":      {"The evidence is too old.", "Dokumentationen er for gammel."},
		"mismatch":   {"The evidence does not match this work.", "Dokumentationen passer ikke til opgaven."},
		"checks":     {"There is no record that the checks passed.", "Det er ikke bekræftet, at alle tjek er bestået."},
		"review":     {"An independent review is missing.", "Der mangler en uafhængig gennemgang."},
		"deployment": {"There is no record that the change is live.", "Det er ikke bekræftet, at ændringen er udgivet."},
		"acceptance": {"A check of the requested change on the live site is missing.", "Der mangler et tjek af den ønskede ændring på hjemmesiden."},
		"website":    {"The live page could not be verified.", "Den offentliggjorte side kunne ikke bekræftes."},
	}
	message := messages[d.Reason]
	if lang == "da" {
		return message[1]
	}
	return message[0]
}

func (d deliveryView) CanFinish() bool {
	return d.Class != "project" && d.State != "changed" && d.State != "finished"
}

func (d deliveryView) CanReopen() bool {
	return d.State != "changed" && d.State != "reopened" && d.State != "retry" &&
		(d.Class != "project" || !d.Confirmed && d.State != "finished")
}

// Only a sent reminder starts the second wait. Missing mail also needs attention.
// Neither condition creates a customer response or changes the queue.
const deliveryAttention = `(d.state='stopped' OR (d.state='reopened' AND ` + suggestionFeature + `) OR (d.state='waiting' AND (
 EXISTS (SELECT 1 FROM portal_work_notices n WHERE n.request_id=d.request_id
    AND n.event=-d.ready_event AND n.sent_at<=statement_timestamp()-interval '72 hours')
 OR d.attempted_at<=statement_timestamp()-interval '7 days' AND NOT EXISTS
    (SELECT 1 FROM portal_work_notices n WHERE n.request_id=d.request_id AND n.event=-d.ready_event AND n.sent_at IS NOT NULL))))`

func (s *Foundation) deliveryViews(ctx context.Context, p Principal, id, client, lang string, operator bool) ([]deliveryView, error) {
	if !s.deliveryReady(ctx) || p.issuer == previewQuoteIssuer {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT q.id,`+requestCurrentTitle+`,d.class,d.state,d.reason,
 CASE WHEN $6='da' THEN d.summary_da ELSE d.summary_en END,d.url,
 CASE WHEN $7 THEN d.details ELSE '' END,d.event,d.confirmed
 FROM public.portal_delivery_history() d JOIN portal_requests q ON (q.id,q.client_id)=(d.request_id,d.client_id)`+requestLatestRevision+`
 JOIN portal_memberships m ON (m.issuer,m.subject,m.incarnation)=($1,$2,$3::uuid) AND NOT m.revoked
 WHERE (($7 AND m.role='operator' AND (q.id=$4 OR ($4='' AND `+deliveryAttention+`)))
 OR (NOT $7 AND m.role='client' AND m.client_id=q.client_id AND (q.id,q.client_id)=($4,$5)
     AND d.reason='' AND (d.state IN ('waiting','reopened') OR d.state='finished'
      AND (d.class<>'project' AND d.details='' OR d.class='project' AND d.confirmed))))
 AND NOT EXISTS (SELECT 1 FROM portal_workspace_settings w WHERE w.workspace_id=q.client_id AND w.closed_at IS NOT NULL)
 AND NOT EXISTS (SELECT 1 FROM portal_request_closures c WHERE c.request_id=q.id AND (c.client_subject IS NOT NULL OR d.class<>'maintenance'))
 AND NOT EXISTS (SELECT 1 FROM portal_orders o JOIN portal_order_withdrawals v ON v.order_id=o.id
    WHERE o.client_id=q.client_id AND (o.request_id=q.id OR o.id=q.project_order_id))
 ORDER BY d.ready_event DESC LIMIT 100`, p.issuer, p.subject, p.membershipIncarnation, id, client, lang, operator)
	if err != nil {
		return nil, errTriageStorage
	}
	deliveries, err := pgx.CollectRows(rows, pgx.RowToStructByPos[deliveryView])
	if err != nil {
		return nil, errTriageStorage
	}
	return deliveries, nil
}

// Role comes from the route. Each topic accepts only its own event and actions.
func (b *browser) submitWorkResponse(role, topic string) http.HandlerFunc {
	ready, anchor := b.foundation.deliveryReady, "#work-delivery"
	switch topic {
	case "question":
		ready, anchor = b.foundation.questionsReady, "#work-questions"
	case "suggestion":
		ready, anchor = b.foundation.suggestionsReady, "#work-suggestions"
	}
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel, p, check, ok := b.captureProposalResponse(r, role)
		defer cancel()
		if !ok || b.practice {
			b.triageError(w, r, ErrDenied)
			return
		}
		id := r.PathValue("id")
		if !ready(ctx) || !opaqueRequestID.MatchString(id) {
			http.NotFound(w, r)
			return
		}
		var event int64
		feedback, valid := parseCustomerAnswer(r, map[string]*int64{topic + "_event": &event})
		if !valid || event == 0 && topic != "suggestion" {
			b.render(w, r, http.StatusBadRequest, "error", "", "")
			return
		}
		var err error
		path := "/portal/requests/"
		if role == "operator" {
			path = "/portal/operator/requests/"
		}
		switch {
		case topic == "delivery" && role == "client" && (feedback.Answer == "works" && feedback.Details == "" || feedback.Answer == "problem" && feedback.Details != ""):
			err = b.foundation.answerDelivery(ctx, p, id, event, feedback, check)
		case topic == "delivery" && role == "operator" && (feedback.Answer == "finish" || feedback.Answer == "reopen") && feedback.Details == "":
			err = b.foundation.decideDelivery(ctx, p, id, event, string(feedback.Answer), check)
		case topic == "question" && role == "client" && (feedback.Answer == "answer" && feedback.Details != "" || feedback.Answer == "maintainer" && feedback.Details == ""):
			err = b.foundation.answerQuestion(ctx, p, id, event, feedback, check)
		case topic == "question" && role == "operator" && feedback.Answer == "resume" && feedback.Details == "":
			err = b.foundation.resumeQuestion(ctx, p, id, event, check)
		case topic == "suggestion" && role == "client" && validSuggestionAnswer(feedback, event) &&
			(feedback.Answer != "automatic" || strings.HasPrefix(feedback.Details, r.PostForm.Get("lang")+":")):
			err = b.foundation.answerSuggestion(ctx, p, id, event, string(feedback.Answer), feedback.Details, check)
		default:
			b.render(w, r, http.StatusBadRequest, "error", "", "")
			return
		}
		switch {
		case err == nil:
			http.Redirect(w, r, b.visible(path+id)+"?lang="+language(r)+anchor, http.StatusSeeOther)
		case errors.Is(err, pgx.ErrNoRows):
			http.NotFound(w, r)
		case errors.Is(err, errAnswerInvalid):
			b.render(w, r, http.StatusBadRequest, "error", "", "")
		case errors.Is(err, errAnswerOutdated), errors.Is(err, errProposalConflict):
			b.render(w, r, http.StatusConflict, "error", "", "")
		default:
			b.triageError(w, r, err)
		}
	}
}

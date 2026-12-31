package identity

// cspell:words forslag siger forslaget online trækker tilbage påmindelse

import (
	"context"
	"strconv"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
)

type suggestionNotice struct {
	requestMail
	Lang string
}

// Turning suggestions off leaves a finished preview open. A reply, a loss
// of paid Pace or expiry stops both emails, even during the contact lookup.
const openSuggestionNotice = `e.state='ready'
 AND e.recorded_at>statement_timestamp()-interval '720 hours'
 AND NOT EXISTS (SELECT 1 FROM portal_suggestion_events newer WHERE newer.feature=e.feature AND newer.seq>e.seq)
 AND public.portal_suggestion_paid(e.project,e.client_id)`

const reminderDue = `e.recorded_at<=statement_timestamp()-interval '336 hours'`

func (s *Foundation) sendSuggestionNotices(ctx context.Context, conn *pgx.Conn, m Mailer) error {
	if !s.suggestionsReady(ctx) {
		return nil
	}
	// The ordinary mail run also retires unanswered previews. A queue
	// full of customer work must not postpone withdrawal until it is idle.
	applications := s.applicationChoices(ctx)
	if err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if _, err := withdrawSuggestions(ctx, tx, applications); err != nil {
			return err
		}
		if !s.suggestionsReady(ctx) || applications != s.applicationChoices(ctx) {
			return ErrDenied
		}
		return nil
	}); err != nil {
		return errTriageStorage
	}
	// The 14 and 30 days both start when the preview is ready. A retry of
	// the initial notice does not move either deadline.
	if _, err := conn.Exec(ctx, `INSERT INTO portal_work_notices(request_id,event,kind)
 SELECT n.request_id,-n.event,n.kind FROM portal_work_notices n
 JOIN portal_suggestion_events e ON (e.project,e.work_event)=(n.request_id,n.event)
 WHERE ($1 OR e.client_id<>'devantler-tech') AND n.kind='suggestion' AND n.event>0 AND n.sent_at IS NOT NULL
 AND public.portal_suggestion_notice_current(e.work_event,true) AND `+reminderDue+` AND `+openSuggestionNotice+`
 ON CONFLICT DO NOTHING`, applications); err != nil {
		return errTriageStorage
	}
	queue := requestMailQueue{
		table: "portal_work_notices", recordSentAt: true,
		outdated: `(q.kind='suggestion' AND (` + inactiveWorkContact + `
 OR NOT EXISTS (SELECT 1 FROM portal_suggestion_events e WHERE (e.project,e.client_id)=(q.request_id,r.client_id)
 AND (e.automatic OR q.queued_at>=clock_timestamp()-interval '3 days')
 AND public.portal_suggestion_notice_current(e.work_event,q.event<0)
 AND (q.event=e.work_event OR q.event=-e.work_event AND ` + reminderDue + `) AND ` + openSuggestionNotice + `)))`,
		// A temporary switch outage cannot revoke advance approval. Ask
		// for a reply only after the preview has lost that approval.
		hold: `EXISTS (SELECT 1 FROM portal_suggestion_events e WHERE
 (e.project,e.client_id)=(q.request_id,r.client_id) AND q.event IN (e.work_event,-e.work_event)
 AND e.automatic AND public.portal_automatic_allowed(e.feature))`,
	}
	s.guardApplicationMail(&queue, applications)
	return sendRequestMails[suggestionNotice](ctx, s, conn, m, queue, progressMailBatch, `
 SELECT q.request_id,r.client_id,q.event,coalesce(r.language,'da') FROM portal_work_notices q
 JOIN portal_requests r ON r.id=q.request_id AND q.kind='suggestion'`)
}

func (item suggestionNotice) mail() requestMail {
	return item.requestMail
}

// Preview text, the preview address and the customer's choices stay in the portal.
func (item suggestionNotice) message(portal, to string) mail.Message {
	subject := "A suggestion is ready for your project"
	body := "Sign in to try the suggestion. It costs nothing extra. It only goes live if you say yes. We withdraw it after 30 days without a reply."
	if item.Event < 0 {
		subject = "A reminder about your suggestion"
	}
	if item.Lang == "da" {
		subject = "Et forslag til dit projekt er klart"
		body = "Log ind for at prøve forslaget. Det koster ikke ekstra. Det kommer kun online, hvis du siger ja. Vi trækker det tilbage efter 30 dage uden svar."
		if item.Event < 0 {
			subject = "En påmindelse om dit forslag"
		}
	}
	link := portal + "/requests/" + item.Request + "?lang=" + item.Lang + "#work-suggestions"
	return mail.Message{
		ID: "suggestion-" + item.Request + "-" + strconv.FormatInt(item.Event, 10), To: to,
		Subject: subject, Body: body + "\n\n" + link + "\n\n" + mailContact(item.Lang) + "\n",
	}
}

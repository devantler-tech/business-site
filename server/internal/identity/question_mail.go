package identity

// cspell:words ansvarlige

import (
	"context"
	"strconv"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
)

// Neither the question nor a customer answer belongs in the email.
type questionNotice struct {
	Request, Client, Lang string
	Event                 int64
}

// A reply or referral to the maintainer cancels even a queued reminder.
// sendRequestMails checks the same question again after the contact lookup.
func (s *Foundation) sendQuestionNotices(ctx context.Context, conn *pgx.Conn, m Mailer) error {
	if !s.questionsReady(ctx) {
		return nil
	}
	const waiting = `SELECT request_id,event FROM public.portal_question_history() WHERE state='waiting'`
	if err := queueWorkReminders(ctx, conn, "question", waiting); err != nil {
		return err
	}
	queue := requestMailQueue{
		table: "portal_work_notices", recordSentAt: true, ready: s.questionsReady,
		outdated: `(q.kind='question' AND (` + staleWorkNotice + `
 OR NOT EXISTS (SELECT 1 FROM public.portal_question_history() d WHERE ` + activeWorkNotice + `
 AND d.state='waiting' AND q.event IN (d.event,-d.event))))`,
	}
	return sendRequestMails[questionNotice](ctx, s, conn, m, queue, progressMailBatch, `
 SELECT q.request_id,r.client_id,coalesce(r.language,'da'),q.event FROM portal_work_notices q
 JOIN portal_requests r ON r.id=q.request_id AND q.kind='question'`)
}

func (item questionNotice) mail() requestMail {
	return requestMail{Request: item.Request, Client: item.Client, Event: item.Event}
}

func (item questionNotice) message(portal, to string) mail.Message {
	subject := "A question about your request"
	body := "Devantler Tech’s AI agent has a question about your request. Sign in to answer or ask for the person responsible for your project."
	if item.Event < 0 {
		subject = "We still need your answer about your request"
	}
	if item.Lang == "da" {
		subject = "Et spørgsmål til din opgave"
		body = "Devantler Techs AI-agent har et spørgsmål til din opgave. Log ind for at svare eller bede om at tale med den ansvarlige for dit projekt."
		if item.Event < 0 {
			subject = "Vi mangler stadig dit svar om din opgave"
		}
	}
	link := portal + "/requests/" + item.Request + "?lang=" + item.Lang + "#work-questions"
	return mail.Message{
		ID: "question-" + item.Request + "-" + strconv.FormatInt(item.Event, 10), To: to,
		Subject: subject, Body: body + "\n\n" + link + "\n\n" + mailContact(item.Lang) + "\n",
	}
}

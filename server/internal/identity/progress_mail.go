package identity

// cspell:words projekt venter dit svar mangler kan arbejde videre klar gennemgang noget leveret fortalte fortælle hvordan fungerer deler desværre domæne virker hjemmeside åbner eget både uden skal ikke gøre mere

import (
	"context"
	"errors"
	"math"
	"strconv"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
)

// progressMailBatch bounds one run, so other queued email is not kept waiting.
const progressMailBatch = 20

// deliveryMailEvent is the event of the email about a delivery. A project has one
// delivery, and the revisions of the shared status start at 1.
const deliveryMailEvent = 0

// domainMailKind is the email about a domain whose names both work. Its event is the
// negative revision of the saved domain.
const domainMailKind = "domain-works"

// declineMailKind is the email about a project that the operator declined before anybody
// ordered it. A project has at most one, below every revision of a domain.
const (
	declineMailKind  = "project-declined"
	declineMailEvent = -math.MaxInt64
)

// progressMail tells a customer that their project needs them. It carries nothing
// from the project: the customer signs in to read it.
type progressMail struct {
	Request, Client, Lang, Kind string
	Event                       int64
}

// progressMailTexts are the subject and the first lines of each kind, in English and Danish.
var progressMailTexts = map[string]map[string][2]string{
	"awaiting-input": {
		"en": {"Your project is waiting for your input", "We need your input before we can continue with your project. Sign in to the portal to see it."},
		"da": {"Dit projekt venter på dit svar", "Vi mangler dit svar, før vi kan arbejde videre på dit projekt. Log ind i portalen for at se det."},
	},
	"ready-for-review": {
		"en": {"Your project is ready for your review", "There is something for you to look at in your project. Sign in to the portal to see it."},
		"da": {"Dit projekt er klar til gennemgang", "Der er noget, du kan se på i dit projekt. Log ind i portalen for at se det."},
	},
	"complete": {
		"en": {"Your project is delivered", "Your project is delivered. Sign in to the portal to see it and tell us how it works for you."},
		"da": {"Dit projekt er leveret", "Dit projekt er leveret. Log ind i portalen for at se det og fortælle os, hvordan det fungerer."},
	},
	"partial": {
		"en": {"Part of your project is delivered", "Part of your project is delivered. Sign in to the portal to see it and tell us how it works for you."},
		"da": {"En del af dit projekt er leveret", "En del af dit projekt er leveret. Log ind i portalen for at se det og fortælle os, hvordan det fungerer."},
	},
	domainMailKind: {
		"en": {"Your domain works", "Your website now opens at your own domain, with and without www. You don’t have to do anything else. Sign in to the portal to see it."},
		"da": {"Dit domæne virker", "Din hjemmeside åbner nu på dit eget domæne, både med og uden www. Du skal ikke gøre mere. Log ind i portalen for at se det."},
	},
	declineMailKind: {
		"en": {"About your project", "Thank you for telling us about your project. We can’t take it on. You haven’t ordered anything, so there is nothing to pay. You can still read your request in the portal."},
		"da": {"Om dit projekt", "Tak, fordi du fortalte os om dit projekt. Vi kan desværre ikke tage opgaven. Du har ikke bestilt noget, så der er intet at betale. Du kan stadig læse din forespørgsel i portalen."},
	},
}

// queueProgressMail queues the email in the transaction that changes the project. A
// status without a text needs nothing from the customer. A portal without a sender
// queues nothing, and the same change gives one email.
func (s *Foundation) queueProgressMail(ctx context.Context, tx pgx.Tx, request, kind string, event int64) error {
	if _, tells := progressMailTexts[kind]; !tells || s.sender() == nil {
		return nil
	}
	if _, err := tx.Exec(ctx, `INSERT INTO portal_progress_mails(request_id,event,kind) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, request, event, kind); err != nil {
		return errTriageStorage
	}
	return nil
}

// queueDeclineMail queues the email in the transaction that closes the project. One that was
// stopped by reopening the project is queued again. One that may have been sent is not.
func (s *Foundation) queueDeclineMail(ctx context.Context, tx pgx.Tx, request string) error {
	if _, err := tx.Exec(ctx, `INSERT INTO portal_progress_mails(request_id,event,kind) VALUES($1,$2,$3)
 ON CONFLICT(request_id,event) DO UPDATE SET state='queued',failed_attempts=0,queued_at=clock_timestamp(),retry_at=clock_timestamp()
 WHERE portal_progress_mails.state='declined'`, request, int64(declineMailEvent), declineMailKind); err != nil {
		return errTriageStorage
	}
	return nil
}

// cancelDeclineMail stops a waiting email in the transaction that opens the project again, so
// closing the project later sends nothing.
func (s *Foundation) cancelDeclineMail(ctx context.Context, tx pgx.Tx, request string) error {
	if _, err := tx.Exec(ctx, `UPDATE portal_progress_mails SET state='declined' WHERE request_id=$1 AND event=$2 AND state='queued'`,
		request, int64(declineMailEvent)); err != nil {
		return errTriageStorage
	}
	return nil
}

// declineMailReady is false while customers can't open their requests, because the email links to one.
func (s *Foundation) declineMailReady(ctx context.Context) bool {
	return s.requestsReady(ctx) && s.customerIntroductionReady(ctx)
}

// progressMailQueue leaves out an email that would no longer help: the status moved
// on, the customer answered it, the project was delivered, the order was withdrawn, the
// operator saved another domain or three days have passed. An email about a declined
// project is left out when the project was opened again.
// A delivery is not announced after the email that the project is complete and its
// Pace starts.
func progressMailQueue(ready func(context.Context) bool) requestMailQueue {
	return requestMailQueue{table: "portal_progress_mails", ready: ready, outdated: `(CASE WHEN q.kind='` + declineMailKind + `' THEN ` + requestMailUnreachable + `
 OR NOT EXISTS (SELECT 1 FROM public.portal_project_archives a WHERE a.request_id=q.request_id)
 OR EXISTS (SELECT 1 FROM portal_orders o WHERE o.request_id=q.request_id)
 ELSE ` + requestMailClosed + `
 OR EXISTS (SELECT 1 FROM portal_orders o JOIN portal_order_withdrawals w ON w.order_id=o.id WHERE o.request_id=q.request_id)
 OR (q.event>0 AND (EXISTS (SELECT 1 FROM portal_project_progress p WHERE p.request_id=q.request_id AND p.revision>q.event)
  OR EXISTS (SELECT 1 FROM portal_project_progress_answers a WHERE a.request_id=q.request_id AND a.revision=q.event)
  OR EXISTS (SELECT 1 FROM portal_project_handoffs h WHERE h.request_id=q.request_id)))
 OR (q.event<0 AND NOT EXISTS (SELECT 1 FROM portal_hosted_domains d WHERE d.request_id=q.request_id AND d.revision=-q.event))
 OR (q.event=0 AND EXISTS (SELECT 1 FROM portal_orders o JOIN portal_order_pace_choices c ON c.order_id=o.id
  JOIN portal_order_completions x ON x.order_id=o.id JOIN portal_pace_agreements p ON p.order_id=o.id AND p.accepted_at>=x.completed_at
  WHERE o.request_id=q.request_id)) END)`}
}

// sendProgressMail emails each customer whose project needs them. A customer without a
// known language gets Danish.
func (s *Foundation) sendProgressMail(ctx context.Context, conn *pgx.Conn, m Mailer) error {
	return errors.Join(
		s.sendProgressMails(ctx, conn, m, s.projectProgressReady, "q.event>=0"),
		// An email about a domain waits while the customer can't see domains.
		s.sendProgressMails(ctx, conn, m, s.hostedDomainReady, "q.kind='"+domainMailKind+"'"),
		s.sendProgressMails(ctx, conn, m, s.declineMailReady, "q.kind='"+declineMailKind+"'"),
	)
}

func (s *Foundation) sendProgressMails(ctx context.Context, conn *pgx.Conn, m Mailer, ready func(context.Context) bool, events string) error {
	return sendRequestMails[progressMail](ctx, s, conn, m, progressMailQueue(ready), progressMailBatch, `SELECT q.request_id,r.client_id,coalesce(r.language,'da'),q.kind,q.event
 FROM portal_progress_mails q JOIN portal_requests r ON r.id=q.request_id AND `+events)
}

func (item progressMail) mail() requestMail {
	return requestMail{Request: item.Request, Client: item.Client, Event: item.Event}
}

func (item progressMail) message(portal, to string) mail.Message {
	text, place := progressMailTexts[item.Kind][item.Lang], "#project-progress"
	switch item.Kind {
	case domainMailKind:
		place = "#hosted-website"
	case declineMailKind:
		place = ""
	}
	return mail.Message{ID: "progress-" + item.Request + "-" + strconv.FormatInt(item.Event, 10), To: to, Subject: text[0],
		Body: text[1] + "\n\n" + portal + "/requests/" + item.Request + "?lang=" + item.Lang + place + "\n\n" + mailContact(item.Lang) + "\n"}
}

// readProgressMail says how the email about the current status or the delivery went.
// It is empty when there is none.
func readProgressMail(ctx context.Context, db projectProgressReader, id string, page projectProgressPage) (string, error) {
	event := page.Revision()
	if page.Handoff != nil {
		event = deliveryMailEvent
	}
	return readProgressMailState(ctx, db, id, event)
}

func readProgressMailState(ctx context.Context, db projectProgressReader, id string, event int64) (string, error) {
	var state string
	if err := db.QueryRow(ctx, `SELECT coalesce((SELECT `+requestMailState+` FROM portal_progress_mails q WHERE q.request_id=$1 AND q.event=$2),'')`, id, event).Scan(&state); err != nil {
		return "", errTriageStorage
	}
	return state, nil
}

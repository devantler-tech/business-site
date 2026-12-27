package identity

// cspell:words projekt venter dit svar mangler kan arbejde videre klar gennemgang noget leveret fortælle hvordan fungerer deler

import (
	"context"
	"strconv"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
)

// progressMailBatch bounds one run, so other queued email is not kept waiting.
const progressMailBatch = 20

// deliveryMailEvent is the event of the email about a delivery. A project has one
// delivery, and the revisions of the shared status start at 1.
const deliveryMailEvent = 0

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
}

// queueProgressMail queues the email in the transaction that changes the project. A
// status without a text needs nothing from the customer. A portal without a sender,
// such as the practice workspace, queues nothing, and the same change gives one email.
func (s *Foundation) queueProgressMail(ctx context.Context, tx pgx.Tx, request, kind string, event int64) error {
	if _, tells := progressMailTexts[kind]; !tells || s.sender() == nil {
		return nil
	}
	if _, err := tx.Exec(ctx, `INSERT INTO portal_progress_mails(request_id,event,kind) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, request, event, kind); err != nil {
		return errTriageStorage
	}
	return nil
}

// progressMailQueue leaves out an email that would no longer help: the status moved
// on, the project was delivered, the order was withdrawn or three days have passed.
// A delivery is not announced after the email that the project is complete and its
// Pace starts.
func (s *Foundation) progressMailQueue() requestMailQueue {
	return requestMailQueue{table: "portal_progress_mails", ready: s.projectProgressReady, outdated: `(` + requestMailClosed + `
 OR EXISTS (SELECT 1 FROM portal_orders o JOIN portal_order_withdrawals w ON w.order_id=o.id WHERE o.request_id=q.request_id)
 OR (q.event>0 AND (EXISTS (SELECT 1 FROM portal_project_progress p WHERE p.request_id=q.request_id AND p.revision>q.event)
  OR EXISTS (SELECT 1 FROM portal_project_handoffs h WHERE h.request_id=q.request_id)))
 OR (q.event=0 AND EXISTS (SELECT 1 FROM portal_orders o JOIN portal_order_pace_choices c ON c.order_id=o.id
  JOIN portal_order_completions x ON x.order_id=o.id JOIN portal_pace_agreements p ON p.order_id=o.id AND p.accepted_at>=x.completed_at
  WHERE o.request_id=q.request_id)))`}
}

// sendProgressMail emails each customer whose project needs them. A customer without a
// known language gets Danish.
func (s *Foundation) sendProgressMail(ctx context.Context, conn *pgx.Conn, m Mailer) error {
	portal, queue := s.portal.Load(), s.progressMailQueue()
	if portal == nil || !queue.ready(ctx) {
		return nil
	}
	if err := queue.declineOutdated(ctx, conn); err != nil {
		return err
	}
	rows, err := conn.Query(ctx, `SELECT q.request_id,r.client_id,coalesce(r.language,'da'),q.kind,q.event
 FROM portal_progress_mails q JOIN portal_requests r ON r.id=q.request_id
 WHERE q.state='queued' AND q.retry_at<=statement_timestamp()
 ORDER BY q.retry_at,q.request_id,q.event LIMIT $1`, progressMailBatch)
	if err != nil {
		return errTriageStorage
	}
	queued, err := pgx.CollectRows(rows, pgx.RowToStructByPos[progressMail])
	if err != nil {
		return errTriageStorage
	}
	return sendEachMail(ctx, queued, queue.ready, func(item progressMail) error {
		return s.sendRequestMail(ctx, conn, m, queue, requestMail{Request: item.Request, Client: item.Client, Event: item.Event},
			func(to string) mail.Message { return item.message(*portal, to) })
	})
}

func (item progressMail) message(portal, to string) mail.Message {
	text := progressMailTexts[item.Kind][item.Lang]
	return mail.Message{ID: "progress-" + item.Request + "-" + strconv.FormatInt(item.Event, 10), To: to, Subject: text[0],
		Body: text[1] + "\n\n" + portal + "/requests/" + item.Request + "?lang=" + item.Lang + "#project-progress\n\n" + mailContact(item.Lang) + "\n"}
}

// readProgressMail says how the email about the current status or the delivery went.
// It is empty when there is none.
func readProgressMail(ctx context.Context, db projectProgressReader, id string, page projectProgressPage) (string, error) {
	event := page.Revision()
	if page.Handoff != nil {
		event = deliveryMailEvent
	}
	var state string
	if err := db.QueryRow(ctx, `SELECT coalesce((SELECT `+requestMailState+` FROM portal_progress_mails q WHERE q.request_id=$1 AND q.event=$2),'')`, id, event).Scan(&state); err != nil {
		return "", errTriageStorage
	}
	return state, nil
}

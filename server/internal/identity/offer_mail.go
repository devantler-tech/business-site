package identity

// cspell:words klar opdateret forespørgsel

import (
	"context"
	"errors"
	"strconv"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
)

// offerMailBatch bounds one run, so other queued email is not kept waiting.
const offerMailBatch = 20

// offerMail tells a customer that an offer is ready. It carries nothing from the
// offer or the request: the customer signs in to read them.
type offerMail struct {
	Request, Client, Lang string
	Event                 int
	Updated               bool // an earlier version was shared before
}

// queueOfferMail queues the email in the transaction that shares the offer. A
// portal without a sender, such as the practice workspace, queues nothing.
func (s *Foundation) queueOfferMail(ctx context.Context, tx pgx.Tx, request string, event int) error {
	if s.sender() == nil {
		return nil
	}
	if _, err := tx.Exec(ctx, `INSERT INTO portal_offer_mails(request_id,event) VALUES($1,$2)`, request, event); err != nil {
		return errTriageStorage
	}
	return nil
}

// offerMailQueue leaves out an email that would no longer help: the offer was
// replaced, withdrawn or answered.
func (s *Foundation) offerMailQueue() requestMailQueue {
	return requestMailQueue{table: "portal_offer_mails", ready: s.sharingReady, outdated: `(` + requestMailClosed + `
 OR EXISTS (SELECT 1 FROM portal_proposal_visibility v WHERE v.request_id=q.request_id AND v.event>q.event)
 OR EXISTS (SELECT 1 FROM portal_proposal_acceptances a WHERE a.request_id=q.request_id AND a.visibility_event=q.event)
 OR EXISTS (SELECT 1 FROM portal_proposal_declines d WHERE d.request_id=q.request_id AND d.visibility_event=q.event))`}
}

// sendOfferMail emails each customer whose offer was shared. A customer without a
// known language gets Danish.
func (s *Foundation) sendOfferMail(ctx context.Context, conn *pgx.Conn, m Mailer) error {
	portal, queue := s.portal.Load(), s.offerMailQueue()
	if portal == nil || !queue.ready(ctx) {
		return nil
	}
	if err := queue.declineOutdated(ctx, conn); err != nil {
		return err
	}
	rows, err := conn.Query(ctx, `SELECT q.request_id,r.client_id,coalesce(r.language,'da'),q.event,
 EXISTS (SELECT 1 FROM portal_proposal_visibility v WHERE v.request_id=q.request_id AND v.event<q.event AND v.action='share')
 FROM portal_offer_mails q JOIN portal_requests r ON r.id=q.request_id
 WHERE q.state='queued' AND q.retry_at<=statement_timestamp()
 ORDER BY q.retry_at,q.request_id,q.event LIMIT $1`, offerMailBatch)
	if err != nil {
		return errTriageStorage
	}
	queued, err := pgx.CollectRows(rows, pgx.RowToStructByPos[offerMail])
	if err != nil {
		return errTriageStorage
	}
	return sendEachMail(ctx, queued, queue.ready, func(item offerMail) error {
		return s.sendRequestMail(ctx, conn, m, queue, requestMail{Request: item.Request, Client: item.Client, Event: int64(item.Event)},
			func(to string) mail.Message { return item.message(*portal, to) })
	})
}

// sendEachMail sends every queued email and joins the failures. It stops early when
// the feature is switched off, the run ends or an outcome can't be recorded.
func sendEachMail[T any](ctx context.Context, queued []T, ready func(context.Context) bool, send func(T) error) error {
	var result error
	for _, item := range queued {
		if !ready(ctx) {
			return result
		}
		err := send(item)
		if ctx.Err() != nil {
			return errors.Join(result, ctx.Err())
		}
		if errors.Is(err, errTriageStorage) {
			return err
		}
		result = errors.Join(result, err)
	}
	return result
}

func (item offerMail) message(portal, to string) mail.Message {
	subject, body := "Your proposal is ready", "Your proposal from Devantler Tech is ready. Sign in to the portal to read it and answer."
	if item.Updated {
		subject, body = "Your proposal has been updated", "There is a new version of your proposal from Devantler Tech. Sign in to the portal to read it and answer."
	}
	if item.Lang == "da" {
		subject, body = "Dit tilbud er klar", "Dit tilbud fra Devantler Tech er klar. Log ind i portalen for at læse det og svare."
		if item.Updated {
			subject, body = "Dit tilbud er opdateret", "Der er en ny version af dit tilbud fra Devantler Tech. Log ind i portalen for at læse den og svare."
		}
	}
	return mail.Message{ID: "offer-" + item.Request + "-" + strconv.Itoa(item.Event), To: to, Subject: subject,
		Body: body + "\n\n" + portal + "/requests/" + item.Request + "?lang=" + item.Lang + "\n\n" + mailContact(item.Lang) + "\n"}
}

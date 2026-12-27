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

var errOfferMailRetry = errors.New("mail: an offer email will be retried")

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

// offerMailOutdated is true for an email that would no longer help: the offer was
// replaced, withdrawn or answered, the request or workspace was closed, nobody has
// access, or the email has waited for three days.
const offerMailOutdated = `(q.queued_at<clock_timestamp()-interval '3 days'
 OR EXISTS (SELECT 1 FROM portal_proposal_visibility v WHERE v.request_id=q.request_id AND v.event>q.event)
 OR EXISTS (SELECT 1 FROM portal_proposal_acceptances a WHERE a.request_id=q.request_id AND a.visibility_event=q.event)
 OR EXISTS (SELECT 1 FROM portal_proposal_declines d WHERE d.request_id=q.request_id AND d.visibility_event=q.event)
 OR EXISTS (SELECT 1 FROM portal_request_closures c WHERE c.request_id=q.request_id)
 OR EXISTS (SELECT 1 FROM portal_workspace_settings w WHERE w.workspace_id=r.client_id AND w.closed_at IS NOT NULL)
 OR NOT EXISTS (SELECT 1 FROM portal_memberships m WHERE m.client_id=r.client_id AND m.role='client' AND NOT m.revoked))`

// sendOfferMail emails each customer whose offer was shared. A customer without a
// known language gets Danish.
func (s *Foundation) sendOfferMail(ctx context.Context, conn *pgx.Conn, m Mailer) error {
	portal := s.portal.Load()
	if portal == nil || !s.sharingReady(ctx) {
		return nil
	}
	if _, err := conn.Exec(ctx, `UPDATE portal_offer_mails q SET state='declined' FROM portal_requests r
 WHERE r.id=q.request_id AND q.state='queued' AND `+offerMailOutdated); err != nil {
		return errTriageStorage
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
	return sendEachMail(ctx, queued, s.sharingReady, func(item offerMail) error { return s.sendOffer(ctx, conn, m, *portal, item) })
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

// sendOffer sends one email. The attempt is recorded before it is made, and only a
// definite failure returns it to the queue.
func (s *Foundation) sendOffer(ctx context.Context, conn *pgx.Conn, m Mailer, portal string, item offerMail) error {
	to, err := s.offerRecipient(ctx, conn, item.Client)
	if errors.Is(err, errTriageStorage) {
		return err
	}
	if err != nil {
		return retryOfferMail(ctx, conn, item)
	}
	if !s.sharingReady(ctx) {
		return nil // Switched off while the address was read. The email stays queued.
	}
	if to == "" {
		return updateOfferMail(ctx, conn, item, `state='declined'`)
	}
	claimed, err := conn.Exec(ctx, `UPDATE portal_offer_mails q SET state='unconfirmed' FROM portal_requests r
 WHERE r.id=q.request_id AND q.request_id=$1 AND q.event=$2 AND q.state='queued' AND NOT `+offerMailOutdated, item.Request, item.Event)
	if err != nil {
		return errTriageStorage
	}
	if claimed.RowsAffected() == 0 {
		return nil // Withdrawn or answered while the address was read.
	}
	err = m.Send(ctx, item.message(portal, to))
	if errors.Is(err, mail.ErrDeliveryUnconfirmed) {
		return err
	}
	if err != nil {
		return retryOfferMail(ctx, conn, item)
	}
	return updateOfferMail(ctx, conn, item, `state='sent'`)
}

// offerRecipient is the workspace's contact address. A customer who has not saved
// one yet gets the email at the address they sign in with. It is empty when the
// portal knows no address.
func (s *Foundation) offerRecipient(ctx context.Context, conn *pgx.Conn, client string) (string, error) {
	var contact string
	if err := conn.QueryRow(ctx, `SELECT coalesce((SELECT email FROM portal_contacts WHERE client_id=$1),'')`, client).Scan(&contact); err != nil {
		return "", errTriageStorage
	}
	if contact != "" || s.customers == nil {
		return contact, nil
	}
	rows, err := conn.Query(ctx, `SELECT m.subject FROM portal_memberships m WHERE m.client_id=$1 AND m.role='client' AND NOT m.revoked
 ORDER BY (SELECT min(t.recorded_at) FROM portal_membership_transitions t WHERE t.issuer=m.issuer AND t.subject=m.subject),m.subject`, client)
	if err != nil {
		return "", errTriageStorage
	}
	subjects, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", errTriageStorage
	}
	var unread error // one account that cannot be read must not hide another member's address
	for _, subject := range subjects {
		id := customerAccountID(subject)
		if id == "" {
			continue
		}
		account, err := s.customers.Account(ctx, id)
		if err != nil {
			unread = err
			continue
		}
		if account.Email != "" && account.EmailVerified {
			return account.Email, nil
		}
	}
	return "", unread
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

func retryOfferMail(ctx context.Context, conn *pgx.Conn, item offerMail) error {
	if err := updateOfferMail(ctx, conn, item, `state='queued',failed_attempts=least(failed_attempts+1,4),
 retry_at=clock_timestamp()+`+mailRetryDelay); err != nil {
		return err
	}
	return errOfferMailRetry
}

// updateOfferMail records an outcome. set is one of the fixed assignments above.
func updateOfferMail(ctx context.Context, conn *pgx.Conn, item offerMail, set string) error {
	return recordMailOutcome(ctx, conn, `UPDATE portal_offer_mails SET `+set+` WHERE request_id=$1 AND event=$2`, item.Request, item.Event)
}

package identity

import (
	"context"
	"errors"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
)

// errRequestMailRetry is reported for an email to a customer that waits for another try.
var errRequestMailRetry = errors.New("mail: an email about a request will be retried")

// requestMail names one queued email about a request, and the workspace it goes to.
type requestMail struct {
	Request, Client string
	Event           int64
}

// requestMailQueue is a table with one row per email about a request and its event.
type requestMailQueue struct {
	table        string // a fixed name
	recordSentAt bool   // the next reminder starts at successful submission
	outdated     string // is true for an email that would no longer help; q is the row and r its request
	hold         string // temporary reason to defer without declining the message
	ready        func(context.Context) bool
}

func (queue requestMailQueue) available() string {
	if queue.hold == "" {
		return ""
	}
	return " AND NOT (" + queue.hold + ")"
}

// requestMailUnreachable is true when the workspace was closed, nobody has access, or the
// email has waited for three days.
const requestMailUnreachable = `q.queued_at<clock_timestamp()-interval '3 days'
 OR EXISTS (SELECT 1 FROM portal_workspace_settings w WHERE w.workspace_id=r.client_id AND w.closed_at IS NOT NULL)
 OR NOT EXISTS (SELECT 1 FROM portal_memberships m WHERE m.client_id=r.client_id AND m.role='client' AND NOT m.revoked)`

// requestMailClosed is also true when the request itself was closed.
const requestMailClosed = requestMailUnreachable + `
 OR EXISTS (SELECT 1 FROM portal_request_closures c WHERE c.request_id=q.request_id)`

// requestMailState is the state of row q for the operator's page.
const requestMailState = `CASE WHEN q.state='queued' AND q.failed_attempts>0 THEN 'retrying' ELSE q.state END`

func (queue requestMailQueue) declineOutdated(ctx context.Context, conn *pgx.Conn) error {
	if _, err := conn.Exec(ctx, `UPDATE `+queue.table+` q SET state='declined' FROM portal_requests r
 WHERE r.id=q.request_id AND q.state='queued' AND `+queue.outdated); err != nil {
		return errTriageStorage
	}
	return nil
}

// queuedRequestMail is a queued email that knows its own text.
type queuedRequestMail interface {
	mail() requestMail
	message(portal, to string) mail.Message
}

// sendRequestMails sends the emails of one queue that are due, at most batch of them.
// query reads them, with q as the queue's row and r as its request.
func sendRequestMails[T queuedRequestMail](ctx context.Context, s *Foundation, conn *pgx.Conn, m Mailer, queue requestMailQueue, batch int, query string) error {
	portal := s.portal.Load()
	if portal == nil || !queue.ready(ctx) {
		return nil
	}
	if err := queue.declineOutdated(ctx, conn); err != nil {
		return err
	}
	rows, err := conn.Query(ctx, query+`
 WHERE q.state='queued' AND q.retry_at<=statement_timestamp()`+queue.available()+`
 ORDER BY q.retry_at,q.request_id,q.event LIMIT $1`, batch)
	if err != nil {
		return errTriageStorage
	}
	queued, err := pgx.CollectRows(rows, pgx.RowToStructByPos[T])
	if err != nil {
		return errTriageStorage
	}
	return sendEachMail(ctx, queued, queue.ready, func(item T) error {
		return s.sendRequestMail(ctx, conn, m, queue, item.mail(),
			func(to string) mail.Message { return item.message(*portal, to) })
	})
}

// sendRequestMail sends one email. The attempt is recorded before it is made, and only
// a definite failure returns it to the queue.
func (s *Foundation) sendRequestMail(ctx context.Context, conn *pgx.Conn, m Mailer, queue requestMailQueue, item requestMail, message func(to string) mail.Message) error {
	to, err := s.requestRecipient(ctx, conn, item.Client)
	if errors.Is(err, errTriageStorage) {
		return err
	}
	if err != nil {
		return queue.retry(ctx, conn, item)
	}
	if !queue.ready(ctx) {
		return nil // Switched off while the address was read. The email stays queued.
	}
	if to == "" {
		return queue.update(ctx, conn, item, `state='declined'`)
	}
	claimed, err := conn.Exec(ctx, `UPDATE `+queue.table+` q SET state='unconfirmed' FROM portal_requests r
 WHERE r.id=q.request_id AND q.request_id=$1 AND q.event=$2 AND q.state='queued' AND NOT `+queue.outdated+queue.available(), item.Request, item.Event)
	if err != nil {
		return errTriageStorage
	}
	if claimed.RowsAffected() == 0 {
		return nil // Outdated while the address was read.
	}
	err = m.Send(ctx, message(to))
	if errors.Is(err, mail.ErrDeliveryUnconfirmed) {
		return err
	}
	if err != nil {
		return queue.retry(ctx, conn, item)
	}
	set := `state='sent'`
	if queue.recordSentAt {
		set += `,sent_at=clock_timestamp()`
	}
	return queue.update(ctx, conn, item, set)
}

// requestRecipient is the workspace's contact address. A customer who has not saved
// one yet gets the email at the address they sign in with. It is empty when the
// portal knows no address.
func (s *Foundation) requestRecipient(ctx context.Context, conn *pgx.Conn, client string) (string, error) {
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

func (queue requestMailQueue) retry(ctx context.Context, conn *pgx.Conn, item requestMail) error {
	if err := queue.update(ctx, conn, item, `state='queued',failed_attempts=least(failed_attempts+1,4),
 retry_at=clock_timestamp()+`+mailRetryDelay); err != nil {
		return err
	}
	return errRequestMailRetry
}

// update records an outcome. set is one of the fixed assignments above.
func (queue requestMailQueue) update(ctx context.Context, conn *pgx.Conn, item requestMail, set string) error {
	return recordMailOutcome(ctx, conn, `UPDATE `+queue.table+` SET `+set+` WHERE request_id=$1 AND event=$2`, item.Request, item.Event)
}

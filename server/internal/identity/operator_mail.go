package identity

// cspell:words forespørgsel tilbud accepteret afvist bestilling fortrudt kunde

import (
	"context"
	"errors"
	"strconv"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
)

// operatorMailBatch bounds one run, so other queued email is not kept waiting.
const operatorMailBatch = 20

var errOperatorMailRetry = errors.New("mail: an operator email will be retried")

// operatorMail tells the operator that a customer did something. It carries nothing
// from the customer: the operator signs in to read it.
type operatorMail struct {
	Kind, Request string
	Version       int
}

// operatorMailTexts are the subject and first line of each kind. The operator reads Danish.
var operatorMailTexts = map[string][2]string{
	"request":    {"Ny forespørgsel i portalen", "En kunde har sendt en ny forespørgsel."},
	"accepted":   {"Et tilbud er accepteret", "En kunde har accepteret dit tilbud."},
	"declined":   {"Et tilbud er afvist", "En kunde har afvist dit tilbud."},
	"order":      {"Ny bestilling i portalen", "En kunde har afgivet en bestilling."},
	"withdrawal": {"En kunde har fortrudt en aftale", "En kunde har fortrudt en aftale."},
}

// EnableOperatorMail emails the operator at to about customers' actions. Without it
// the portal sends no such email.
func (s *Foundation) EnableOperatorMail(to string) error {
	if to == "" {
		return errors.New("the operator's email address is not configured")
	}
	s.operatorMail.Store(&to)
	return nil
}

// queueOperatorMail finds the events that have no email yet. The primary key gives
// one email for one event. An event from more than a week ago is old news: turning
// the emails on never announces the portal's whole history.
const queueOperatorMail = `INSERT INTO portal_operator_mails(kind,request_id,version)
 SELECT 'request',id,0 FROM portal_requests WHERE submitted_at>clock_timestamp()-interval '7 days'
 UNION ALL
 SELECT 'accepted',request_id,proposal_version FROM portal_proposal_acceptances WHERE recorded_at>clock_timestamp()-interval '7 days'
 UNION ALL
 SELECT 'declined',request_id,proposal_version FROM portal_proposal_declines WHERE recorded_at>clock_timestamp()-interval '7 days'
 UNION ALL
 SELECT 'order',request_id,0 FROM portal_orders WHERE placed_at>clock_timestamp()-interval '7 days'
 UNION ALL
 SELECT 'withdrawal',o.request_id,0 FROM portal_order_withdrawals w JOIN portal_orders o ON o.id=w.order_id WHERE w.withdrawn_at>clock_timestamp()-interval '7 days'
 ON CONFLICT DO NOTHING`

// sendOperatorMail emails the operator once about each new event.
func (s *Foundation) sendOperatorMail(ctx context.Context, conn *pgx.Conn, m Mailer) error {
	to, portal := s.operatorMail.Load(), s.portal.Load()
	if to == nil || portal == nil {
		return nil
	}
	if _, err := conn.Exec(ctx, queueOperatorMail); err != nil {
		return errTriageStorage
	}
	rows, err := conn.Query(ctx, `SELECT kind,request_id,version FROM portal_operator_mails
 WHERE state='queued' AND retry_at<=statement_timestamp() ORDER BY retry_at,request_id,kind,version LIMIT $1`, operatorMailBatch)
	if err != nil {
		return errTriageStorage
	}
	queued, err := pgx.CollectRows(rows, pgx.RowToStructByPos[operatorMail])
	if err != nil {
		return errTriageStorage
	}
	var result error
	for _, item := range queued {
		if !s.ready(ctx) {
			return result
		}
		err := sendOperatorEvent(ctx, conn, m, item, *portal, *to)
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

// sendOperatorEvent sends one email. The attempt is recorded before it is made, and
// only a definite failure returns it to the queue.
func sendOperatorEvent(ctx context.Context, conn *pgx.Conn, m Mailer, item operatorMail, portal, to string) error {
	if err := updateOperatorMail(ctx, conn, item, `state='unconfirmed'`); err != nil {
		return err
	}
	err := m.Send(ctx, item.message(portal, to))
	if errors.Is(err, mail.ErrDeliveryUnconfirmed) {
		return err
	}
	if err != nil {
		if err = updateOperatorMail(ctx, conn, item, `state='queued',failed_attempts=least(failed_attempts+1,4),
 retry_at=clock_timestamp()+`+mailRetryDelay); err != nil {
			return err
		}
		return errOperatorMailRetry
	}
	return updateOperatorMail(ctx, conn, item, `state='sent'`)
}

func (item operatorMail) message(portal, to string) mail.Message {
	text := operatorMailTexts[item.Kind]
	return mail.Message{ID: "operator-" + item.Kind + "-" + item.Request + "-" + strconv.Itoa(item.Version), To: to, Subject: text[0],
		Body: text[1] + " Log ind i portalen for at se mere.\n\n" + portal + "/operator/requests/" + item.Request + "?lang=da\n"}
}

// updateOperatorMail records an outcome. set is one of the fixed assignments above.
func updateOperatorMail(ctx context.Context, conn *pgx.Conn, item operatorMail, set string) error {
	return recordMailOutcome(ctx, conn, `UPDATE portal_operator_mails SET `+set+` WHERE kind=$1 AND request_id=$2 AND version=$3`, item.Kind, item.Request, item.Version)
}

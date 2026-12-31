package identity

// cspell:words ændring portalen galt projektet

import (
	"context"
	"strconv"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
)

func (s *Foundation) queueWorkNotice(ctx context.Context, tx pgx.Tx, id string, event int64) error {
	if s.sender() == nil {
		return nil
	}
	return enqueueWorkNotice(ctx, tx, id, event, "delivery")
}

func enqueueWorkNotice(ctx context.Context, tx pgx.Tx, id string, event int64, kind string) error {
	if event <= 0 {
		return errTriageStorage
	}
	if _, err := tx.Exec(ctx, `INSERT INTO portal_work_notices(request_id,event,kind) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, id, event, kind); err != nil {
		return errTriageStorage
	}
	return nil
}

// Start the clock only after the sender accepted the first message. The second
// message has its own retry state. Neither a retry nor a restart can add a third.
func queueWorkReminders(ctx context.Context, conn *pgx.Conn, kind, waitingQuery string) error {
	_, err := conn.Exec(ctx, `INSERT INTO portal_work_notices(request_id,event,kind)
 SELECT n.request_id,-n.event,n.kind FROM portal_work_notices n
 JOIN (`+waitingQuery+`) waiting(request_id,event) USING (request_id,event)
 JOIN portal_requests q ON q.id=n.request_id
 WHERE n.kind=$1 AND n.event>0 AND n.sent_at<=statement_timestamp()-interval '72 hours'
 AND NOT `+projectArchived+`
 ON CONFLICT DO NOTHING`, kind)
	if err != nil {
		return errTriageStorage
	}
	return nil
}

type workNotice struct {
	Request, Client, Lang string
	Event                 int64
	Project               bool
	Summary, URL          string
}

// A fix can still be delivered on a project the operator closed. Work on
// a cancelled request or a withdrawn order is never announced.
const activeWorkNotice = `(d.request_id,d.client_id)=(q.request_id,r.client_id)
 AND (q.event>0 OR NOT EXISTS (SELECT 1 FROM portal_requests q WHERE q.id=r.id AND ` + projectArchived + `))
 AND NOT EXISTS (SELECT 1 FROM portal_request_closures c WHERE c.request_id=q.request_id
    AND (c.client_subject IS NOT NULL OR d.class<>'maintenance'))
 AND NOT EXISTS (SELECT 1 FROM portal_orders o JOIN portal_order_withdrawals v ON v.order_id=o.id
    WHERE o.client_id=r.client_id AND (o.request_id=r.id OR o.id=r.project_order_id))`

const inactiveWorkContact = `EXISTS (SELECT 1 FROM portal_workspace_settings w WHERE w.workspace_id=r.client_id AND w.closed_at IS NOT NULL)
 OR NOT EXISTS (SELECT 1 FROM portal_memberships m WHERE m.client_id=r.client_id AND m.role='client' AND NOT m.revoked)`

const staleWorkNotice = `q.queued_at<clock_timestamp()-interval '3 days' OR ` + inactiveWorkContact

const currentDeliveryNotice = ` FROM public.portal_delivery_history() d
 WHERE ` + activeWorkNotice + `
 AND (q.event=d.ready_event OR q.event=-d.ready_event AND d.state='waiting')
 AND d.reason='' AND d.details='' AND (d.state='waiting' OR d.state='finished' AND d.class<>'project')`

// Check the exact attempt again in the UPDATE that claims the email. A
// replacement, a problem report or an answer while reading contacts wins.
func (s *Foundation) sendWorkNotices(ctx context.Context, conn *pgx.Conn, m Mailer) error {
	if !s.deliveryReady(ctx) {
		return nil
	}
	if err := queueWorkReminders(ctx, conn, "delivery", `SELECT request_id,ready_event FROM public.portal_delivery_history() WHERE state='waiting'`); err != nil {
		return err
	}
	queue := requestMailQueue{table: "portal_work_notices", recordSentAt: true, ready: s.deliveryReady,
		outdated: `(q.kind='delivery' AND (` + staleWorkNotice + `
 OR NOT EXISTS (SELECT 1` + currentDeliveryNotice + `)))`}
	return sendRequestMails[workNotice](ctx, s, conn, m, queue, progressMailBatch, `SELECT q.request_id,r.client_id,coalesce(r.language,'da'),q.event,
 eligible.project,eligible.summary,eligible.url
 FROM portal_work_notices q JOIN portal_requests r ON r.id=q.request_id AND q.kind='delivery'
 CROSS JOIN LATERAL (SELECT d.class='project' AS project,
 CASE WHEN r.language='en' THEN d.summary_en ELSE d.summary_da END AS summary,d.url`+currentDeliveryNotice+`) eligible`)
}

func (item workNotice) mail() requestMail {
	return requestMail{Request: item.Request, Client: item.Client, Event: item.Event}
}

func (item workNotice) message(portal, to string) mail.Message {
	da := item.Lang == "da"
	subject, action := "Your change is live", "If anything is wrong, reopen the work in the portal."
	if da {
		subject, action = "Din ændring er online", "Hvis noget er galt, kan du åbne opgaven igen i portalen."
	}
	if item.Project {
		subject, action = "Please check your project", "Confirm the work or tell us what is wrong in the portal."
		if da {
			subject, action = "Tjek dit projekt", "Bekræft arbejdet i portalen, eller fortæl os, hvad der er galt."
		}
		if item.Event < 0 {
			subject = "We still need your answer about the project"
			if da {
				subject = "Vi mangler stadig dit svar om projektet"
			}
		}
	}
	return mail.Message{ID: "delivery-" + item.Request + "-" + strconv.FormatInt(item.Event, 10), To: to, Subject: subject,
		Body: item.Summary + "\n\n" + item.URL + "\n\n" + action + "\n\n" + portal + "/requests/" + item.Request + "?lang=" + item.Lang + "#work-delivery\n\n" + mailContact(item.Lang) + "\n"}
}

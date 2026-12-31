package identity

// cspell:words overskredet hvornår snart leveres leveringsfrist leveret højst dage svaret ventede annulleret opsagt levering brug forespørgsel tilbud accepteret afvist bestilling fortrudt kunde meldt problemer ulovligt indhold indberetninger indberetning venter ventet arbejdsdage venligt spørgsmål hjælpe videre nyhed når frem timer endnu kundes seks

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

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
	Last          *time.Time // the last month of what the customer ended
}

// reportMail tells the operator that new reports of one kind arrived. It carries nothing
// from the reports.
type reportMail struct {
	Kind    reportKind
	Reports []string
}

// operatorMailTexts are the subject and first line of each kind. The operator reads Danish.
var operatorMailTexts = map[string][2]string{
	// cspell:words hjemmeside svarer igen gange
	"website-down": {"En hjemmeside svarer ikke", "En hjemmeside har ikke svaret to gange i træk."},
	"website-up":   {"En hjemmeside svarer igen", "Hjemmesiden svarer igen."},
	// cspell:words bekræftet materialet
	"website-materials": {"En kunde har bekræftet materialet", "En kunde har bekræftet, at materialet til en hjemmeside er klart."},

	"request":         {"Ny forespørgsel i portalen", "En kunde har sendt en ny forespørgsel."},
	"accepted":        {"Et tilbud er accepteret", "En kunde har accepteret dit tilbud."},
	"declined":        {"Et tilbud er afvist", "En kunde har afvist dit tilbud."},
	"order":           {"Ny bestilling i portalen", "En kunde har afgivet en bestilling."},
	"withdrawal":      {"En kunde har fortrudt en aftale", "En kunde har fortrudt en aftale."},
	"feedback":        {"En kunde har svaret på en levering", "En kunde har svaret på en levering og har brug for dig."},
	"answer":          {"En kunde har svaret i et projekt", "Et projekt ventede på en kunde, og kunden har nu svaret."},
	"cancelled":       {"En kunde har annulleret en forespørgsel", "En kunde har annulleret sin forespørgsel."},
	"hosting-ended":   {"En kunde har opsagt hosting", "En kunde har opsagt hosting."},
	"pace-ended":      {"En kunde har opsagt Pace", "En kunde har opsagt Pace."},
	"pace-withdrawn":  {"En kunde har fortrudt en Pace-aftale", "En kunde har fortrudt en Pace-aftale."},
	"request-waiting": {"En forespørgsel venter på et tilbud", "En forespørgsel har ventet to arbejdsdage på et tilbud."},
	"offer-waiting":   {"Et tilbud venter på svar", "Et tilbud har ventet en uge på svar. Et venligt spørgsmål kan hjælpe kunden videre."},
	"news-late":       {"En nyhed når ikke frem til hjemmesiden", "En kundes nyhed har ventet i seks timer og er ikke på hjemmesiden endnu."},
	"delivery-near":   {"Et projekt skal snart leveres", "Der er højst tre dage til den aftalte levering af et projekt."},
	"delivery-late":   {"En leveringsfrist er overskredet", "Et projekt er ikke leveret til den aftalte dato. Skriv til kunden, hvornår det er klar."},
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
// the emails on never announces the portal's whole history. sendNewCustomerMail tells
// about the requests of customers who opened a workspace themselves.
var queueOperatorMail = `INSERT INTO portal_operator_mails(kind,request_id,version)
 SELECT 'request',q.id,0 FROM portal_requests q WHERE NOT q.started_by_operator AND q.submitted_at>clock_timestamp()-interval '7 days' AND NOT ` + newCustomer("q.client_id") + `
 AND NOT ` + suggestionFeature + `
 AND NOT EXISTS (SELECT 1 FROM portal_operator_mails m WHERE m.kind='new-customer' AND m.request_id=q.id)
 UNION ALL
 SELECT 'accepted',request_id,proposal_version FROM portal_proposal_acceptances WHERE recorded_at>clock_timestamp()-interval '7 days'
 UNION ALL
 SELECT 'declined',request_id,proposal_version FROM portal_proposal_declines WHERE recorded_at>clock_timestamp()-interval '7 days'
 UNION ALL
 SELECT 'order',request_id,0 FROM portal_orders WHERE placed_at>clock_timestamp()-interval '7 days'
 UNION ALL
 SELECT 'withdrawal',o.request_id,0 FROM portal_order_withdrawals w JOIN portal_orders o ON o.id=w.order_id WHERE w.withdrawn_at>clock_timestamp()-interval '7 days'
 UNION ALL
 SELECT 'feedback',request_id,0 FROM portal_project_feedback WHERE outcome<>'works' AND received_at>clock_timestamp()-interval '7 days'
 UNION ALL
 SELECT 'answer',request_id,revision::integer FROM portal_project_progress_answers WHERE received_at>clock_timestamp()-interval '7 days'
 ON CONFLICT DO NOTHING`

// queueReportMail finds the reports that have no email yet. The reports that arrive
// within an hour of the latest email of their kind wait and then share one.
const queueReportMail = `INSERT INTO portal_operator_mails(kind,report_id)
 SELECT kind,id FROM portal_issue_reports r WHERE received_at>clock_timestamp()-interval '7 days'
 AND NOT EXISTS (SELECT 1 FROM portal_operator_mails m WHERE m.kind=r.kind AND m.retry_at>clock_timestamp()-interval '1 hour')
 ON CONFLICT DO NOTHING`

// sendOperatorMail emails the operator once about each new event, about new reports, about new customers
// and about closed sign-ins that are due for deletion.
func (s *Foundation) sendOperatorMail(ctx context.Context, conn *pgx.Conn, m Mailer) error {
	to, portal := s.operatorMail.Load(), s.portal.Load()
	if to == nil || portal == nil {
		return nil
	}
	if _, err := conn.Exec(ctx, queueOperatorMail); err != nil {
		return errTriageStorage
	}
	if _, err := conn.Exec(ctx, queueLeavingMail); err != nil {
		return errTriageStorage
	}
	if _, err := conn.Exec(ctx, queueWaitingMail); err != nil {
		return errTriageStorage
	}
	if s.projectProgressReady(ctx) {
		if _, err := conn.Exec(ctx, queueDeliveryMail); err != nil {
			return errTriageStorage
		}
	}
	if s.newsReady(ctx) {
		if _, err := conn.Exec(ctx, queueLateNewsMail); err != nil {
			return errTriageStorage
		}
	}
	if _, err := conn.Exec(ctx, queueReportMail); err != nil {
		return errTriageStorage
	}
	if _, err := conn.Exec(ctx, queueNewCustomerMail); err != nil {
		return errTriageStorage
	}
	if s.agentActivityReady(ctx) {
		return errors.Join(s.queueSignInMail(ctx, conn), s.sendAgentMail(ctx, conn, m, *portal, *to, time.Now()))
	}
	return errors.Join(s.queueSignInMail(ctx, conn), s.sendOperatorEvents(ctx, conn, m, *portal, *to), s.sendReportMail(ctx, conn, m, *portal, *to, false),
		s.sendNewCustomerMail(ctx, conn, m, *portal, *to), s.sendSignInMail(ctx, conn, m, *portal, *to))
}

// Drop reminders when a customer answers or the underlying feature is off.
var currentOperatorEvents = ` AND ($4 OR kind NOT IN ('website-down','website-up'))
 AND ($5 OR kind<>'website-materials')
 AND (kind NOT IN ('request-waiting','offer-waiting') OR (kind,request_id,version) IN (` + waitingSales + `))
 AND (kind<>'news-late' OR ($2 AND (kind,request_id,version) IN (` + lateNews + `)))
 AND (kind NOT IN ('delivery-near','delivery-late') OR ($3 AND (kind,request_id,version) IN (` + lateDeliveries + `)))`

// sendOperatorEvents leaves out a sale, news or a delivery that stopped waiting after its email was queued.
func (s *Foundation) sendOperatorEvents(ctx context.Context, conn *pgx.Conn, m Mailer, portal, to string) error {
	rows, err := conn.Query(ctx, `SELECT kind,request_id,version,last_month FROM portal_operator_mails
 WHERE request_id IS NOT NULL AND kind<>'new-customer' AND state='queued' AND retry_at<=statement_timestamp()
 `+currentOperatorEvents+`
 ORDER BY retry_at,request_id,kind,version LIMIT $1`, operatorMailBatch, s.newsReady(ctx), s.projectProgressReady(ctx), s.websiteReady(ctx), s.websiteMaterialsReady(ctx))
	if err != nil {
		return errTriageStorage
	}
	queued, err := pgx.CollectRows(rows, pgx.RowToStructByPos[operatorMail])
	if err != nil {
		return errTriageStorage
	}
	return sendEachMail(ctx, queued, s.ready, func(item operatorMail) error {
		if !s.operatorEventReady(ctx, item.Kind) {
			return nil // It stays queued.
		}
		// Earlier messages can take time. Claim this one only if it still applies.
		tag, err := conn.Exec(ctx, `UPDATE portal_operator_mails SET `+reserveOperatorMessage+`
 WHERE (kind,request_id,version)=($1,$6,$7) AND state='queued' AND retry_at<=statement_timestamp()`+currentOperatorEvents,
			item.Kind, s.newsReady(ctx), s.projectProgressReady(ctx), s.websiteReady(ctx), s.websiteMaterialsReady(ctx), item.Request, item.Version)
		if err != nil {
			return errTriageStorage
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		return sendReservedOperatorMessage(ctx, m, item.message(portal, to), func(set string) error { return updateOperatorMail(ctx, conn, item, set) })
	})
}

// operatorEventReady reports whether the feature behind an event is on. One that is turned off while
// the emails go out stops the rest of its own.
func (s *Foundation) operatorEventReady(ctx context.Context, kind string) bool {
	switch kind {
	case "website-down", "website-up":
		return s.websiteReady(ctx)
	case "website-materials":
		return s.websiteMaterialsReady(ctx)
	case "news-late":
		return s.newsReady(ctx)
	case "delivery-near", "delivery-late":
		return s.projectProgressReady(ctx)
	}
	return true
}

// sendReportMail sends one email for all the waiting reports of a kind.
func (s *Foundation) sendReportMail(ctx context.Context, conn *pgx.Conn, m Mailer, portal, to string, daily bool) error {
	rows, err := conn.Query(ctx, `SELECT kind,array_agg(report_id ORDER BY report_id) FROM portal_operator_mails
 WHERE report_id IS NOT NULL AND state='queued'
 AND (NOT $1 OR kind='hosting' AND NOT EXISTS (SELECT 1 FROM portal_hosting_notice_decisions d WHERE d.report_id=portal_operator_mails.report_id))
 GROUP BY kind HAVING max(retry_at)<=statement_timestamp() ORDER BY kind`, daily)
	if err != nil {
		return errTriageStorage
	}
	queued, err := pgx.CollectRows(rows, pgx.RowToStructByPos[reportMail])
	if err != nil {
		return errTriageStorage
	}
	return sendEachMail(ctx, queued, s.ready, func(item reportMail) error {
		message := item.message(portal, to)
		if daily {
			if !s.agentActivityReady(ctx) {
				return nil
			}
			message = item.decisionMessage(portal, to)
		}
		return sendOperatorMessage(ctx, m, message, func(set string) error {
			return recordMailOutcome(ctx, conn, `UPDATE portal_operator_mails SET `+set+` WHERE report_id=ANY($1)`, item.Reports)
		})
	})
}

const reserveOperatorMessage = `state='unconfirmed',retry_at=clock_timestamp()`

// sendOperatorMessage sends one email. The attempt and its time are recorded first, and
// only a definite failure returns it to the queue. update records an outcome.
func sendOperatorMessage(ctx context.Context, m Mailer, message mail.Message, update func(set string) error) error {
	if err := update(reserveOperatorMessage); err != nil {
		return err
	}
	return sendReservedOperatorMessage(ctx, m, message, update)
}

func sendReservedOperatorMessage(ctx context.Context, m Mailer, message mail.Message, update func(set string) error) error {
	err := m.Send(ctx, message)
	if errors.Is(err, mail.ErrDeliveryUnconfirmed) {
		return err
	}
	if err != nil {
		if err = update(`state='queued',failed_attempts=least(failed_attempts+1,4),
 retry_at=clock_timestamp()+` + mailRetryDelay); err != nil {
			return err
		}
		return errOperatorMailRetry
	}
	return update(`state='sent'`)
}

func (item operatorMail) message(portal, to string) mail.Message {
	subject, text := operatorMailText(item.Kind, item.Last)
	return mail.Message{ID: "operator-" + strings.ReplaceAll(item.Kind, ":", "-") + "-" + item.Request + "-" + strconv.Itoa(item.Version), To: to, Subject: subject,
		Body: text + " Log ind i portalen for at se mere.\n\n" + portal + "/operator/requests/" + item.Request + "?lang=da\n"}
}

func (item reportMail) message(portal, to string) mail.Message {
	path, subject, text := issueReportInbox, "Et problem er meldt i portalen", "Der er meldt et nyt problem i portalen."
	if len(item.Reports) > 1 {
		text = "Der er meldt " + strconv.Itoa(len(item.Reports)) + " nye problemer i portalen."
	}
	if item.Kind == hostingReport {
		path, subject, text = hostingNoticeInbox, "En indberetning om ulovligt indhold", "Der er en ny indberetning om ulovligt indhold."
		if len(item.Reports) > 1 {
			text = "Der er " + strconv.Itoa(len(item.Reports)) + " nye indberetninger om ulovligt indhold."
		}
	}
	link := portal + strings.TrimPrefix(path, "/portal") + "?lang=da"
	if len(item.Reports) == 1 {
		link += "&report=" + item.Reports[0]
	}
	return mail.Message{ID: "operator-" + string(item.Kind) + "-" + item.Reports[0], To: to, Subject: subject,
		Body: text + " Log ind i portalen for at se mere.\n\n" + link + "\n"}
}

// updateOperatorMail records an outcome. set is one of the fixed assignments above.
func updateOperatorMail(ctx context.Context, conn *pgx.Conn, item operatorMail, set string) error {
	return recordMailOutcome(ctx, conn, `UPDATE portal_operator_mails SET `+set+` WHERE kind=$1 AND request_id=$2 AND version=$3`, item.Kind, item.Request, item.Version)
}

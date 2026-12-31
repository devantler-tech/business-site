package identity

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
)

// Use the switches behind the actual decision form. In particular a
// reviewed fix needs both the review gate and the included-task gate.
func (s *Foundation) noticeGates(ctx context.Context) (topics, scopes []string) {
	if !s.workPauseReady(ctx) || !s.triageReady(ctx) {
		return nil, nil
	}
	topics = []string{"question"}
	if s.deliveryReady(ctx) {
		topics = append(topics, "delivery")
	}
	if s.questionsReady(ctx) {
		topics = append(topics, "conversation", "referral")
	}
	if s.stopReady(ctx, false, false) {
		scopes = append(scopes, "project")
	}
	linked := s.stopReady(ctx, true, false)
	if linked {
		scopes = append(scopes, "linked")
	}
	if s.stopReady(ctx, false, true) {
		scopes = append(scopes, "maintenance")
		if linked {
			scopes = append(scopes, "reported")
		}
	}
	return topics, scopes
}

// sendAgentMail shares the existing operator queue and mail lock. Only work
// events need their own keys. Recheck the underlying work gates on dispatch.
func (s *Foundation) sendAgentMail(ctx context.Context, conn *pgx.Conn, m Mailer, portal, to string, now time.Time) error {
	// Unlike everyday news, unanswered delivery feedback remains actionable
	// after the regular operator queue's seven-day window has passed.
	if _, err := conn.Exec(ctx, `INSERT INTO portal_operator_mails(kind,request_id,version)
 SELECT 'feedback',p.request_id,0 FROM portal_project_feedback p WHERE p.outcome<>'works'
 AND NOT EXISTS (SELECT 1 FROM portal_feedback_follow_ups f WHERE f.request_id=p.request_id)
 ON CONFLICT DO NOTHING`); err != nil {
		return errTriageStorage
	}
	topics, scopes := s.noticeGates(ctx)
	if len(scopes) > 0 {
		if _, err := conn.Exec(ctx, `INSERT INTO portal_agent_mails(work_event,retry_at)
 SELECT event_id,at_time FROM public.portal_agent_notices()
 WHERE topic=ANY($1) AND scope=ANY($2) ON CONFLICT DO NOTHING`, topics, scopes); err != nil {
			return errTriageStorage
		}
	}
	return errors.Join(s.sendAlerts(ctx, conn, m, portal, to), s.sendReportMail(ctx, conn, m, portal, to, true),
		s.sendDailyMail(ctx, conn, m, portal, to, now))
}

type maintainerAlert struct {
	Kind, Request     string
	Version, Question int64
	Scope             string
}

// A recovery, address correction, answer or closed case can make an alert
// obsolete while it waits for a retry. Check the same live facts each time.
const maintainerAlerts = `SELECT m.kind,m.request_id,m.version AS event,0 AS question,'' AS scope
 FROM portal_operator_mails m WHERE state='queued' AND retry_at<=statement_timestamp() AND (
  (kind='feedback' AND NOT EXISTS (SELECT 1 FROM portal_feedback_follow_ups f WHERE f.request_id=m.request_id))
  OR (kind='website-down' AND EXISTS (SELECT 1 FROM portal_hosted_websites w JOIN portal_orders o USING(request_id,client_id)
   WHERE w.request_id=m.request_id AND w.down AND w.incident=m.version AND ` + liveHostedProject + `)))
 UNION ALL
 SELECT a.topic,a.request_id,a.event_id,a.question,a.scope
 FROM public.portal_agent_notices() a JOIN portal_agent_mails m ON m.work_event=a.event_id
 WHERE a.question IS NOT NULL AND m.state='queued' AND m.retry_at<=statement_timestamp()`

func (s *Foundation) sendAlerts(ctx context.Context, conn *pgx.Conn, m Mailer, portal, to string) error {
	topics, scopes := s.noticeGates(ctx)
	if _, maintainer := s.workMaintainer(); maintainer == "" {
		topics = nil
	}
	rows, err := conn.Query(ctx, `SELECT * FROM (`+maintainerAlerts+`) alerts
 WHERE (kind<>'website-down' OR $2) AND (question=0 OR kind=ANY($3) AND scope=ANY($4))
 AND NOT EXISTS (SELECT 1 FROM portal_requests q WHERE q.id=alerts.request_id AND `+projectArchived+`)
 ORDER BY kind='website-down' DESC,event,request_id LIMIT $1`, operatorMailBatch, s.websiteReady(ctx),
		topics, scopes)
	if err != nil {
		return errTriageStorage
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[maintainerAlert])
	if err != nil {
		return errTriageStorage
	}
	return sendEachMail(ctx, items, s.agentActivityReady, func(a maintainerAlert) error {
		allowed, enabled := s.noticeGates(ctx)
		if !s.operatorEventReady(ctx, a.Kind) || a.Question != 0 && (!slices.Contains(allowed, a.Kind) || !slices.Contains(enabled, a.Scope)) {
			return nil
		}
		update := func(set string) string {
			if a.Question != 0 {
				return "UPDATE portal_agent_mails SET " + set + " WHERE work_event=$1"
			}
			return "UPDATE portal_operator_mails SET " + set + " WHERE version=$1 AND kind=$2 AND request_id=$3"
		}
		args := []any{a.Version, a.Kind, a.Request}
		tag, err := conn.Exec(ctx, update(`state='unconfirmed',retry_at=clock_timestamp()`)+`
 AND EXISTS (SELECT 1 FROM (`+maintainerAlerts+`) live WHERE (event,kind,request_id,question)=($1,$2,$3,$4))`, append(args, a.Question)...)
		if err != nil {
			return errTriageStorage
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		return sendReservedOperatorMessage(ctx, m, a.message(portal, to), func(set string) error {
			if a.Question != 0 {
				return recordMailOutcome(ctx, conn, update(set), a.Version)
			}
			return recordMailOutcome(ctx, conn, update(set), args...)
		})
	})
}

// The destination is a configured mailbox, with no browser language. Send
// one short message in both languages and link to the signed-in page.
func maintainerLinks(path, suffix string) string {
	return "\n\n" + path + "?lang=da" + suffix + "\n" + path + "?lang=en" + suffix + "\n"
}

func (a maintainerAlert) message(portal, to string) mail.Message {
	subject, text, suffix := "En kunde venter på svar / A customer needs an answer",
		"Tjek kundens svar på leveringen.\nCheck the customer's feedback on the delivery.", "#customer-feedback"
	switch a.Kind {
	case "website-down":
		subject, text, suffix = "En hjemmeside svarer ikke / A website is down",
			"En hjemmeside har ikke svaret to gange i træk.\nA website failed two checks in a row.", "#hosted-website"
	case "referral":
		text, suffix = "En kunde venter på svar.\nA customer asked to speak to you.", "#work-questions"
	case "conversation":
		subject, text, suffix = "En agent venter på svar / An agent needs an answer",
			"Må arbejdet fortsætte?\nCan the work continue?", "#work-questions"
	case "delivery":
		subject, text, suffix = "En levering venter på svar / A delivery needs a decision",
			"Tjek leveringen i portalen.\nReview the delivery in the portal.", "#work-delivery"
	case "question":
		subject, text, suffix = "En agent venter på svar / An agent needs an answer",
			"Må arbejdet fortsætte?\nCan the work continue?", "&question="+strconv.FormatInt(a.Question, 10)+"#work-answer"
	}
	return mail.Message{ID: "operator-" + a.Kind + "-" + a.Request + "-" + strconv.FormatInt(a.Version, 10), To: to, Subject: subject,
		Body: text + maintainerLinks(portal+"/operator/requests/"+a.Request, suffix)}
}

func (item reportMail) decisionMessage(portal, to string) mail.Message {
	suffix := ""
	if len(item.Reports) == 1 {
		suffix = "&report=" + item.Reports[0]
	}
	return mail.Message{ID: "operator-hosting-" + item.Reports[0], To: to, Subject: "En indberetning kræver svar / A report needs a decision",
		Body: "Tag stilling til indholdet.\nReview the reported content." + maintainerLinks(portal+strings.TrimPrefix(hostingNoticeInbox, "/portal"), suffix)}
}

package identity

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

type questionHistory struct {
	Operator bool
	Rows     []questionView
}

type questionView struct {
	Request, Title, Lang, State, Reason, Question, Answer string
	Event, Latest                                         int64
	Asked                                                 time.Time
	Answered                                              *time.Time
	Reminded                                              bool
}

func (item questionView) Paused() bool {
	switch item.State {
	case "waiting", "escalated", "blocked", "limit":
		return true
	}
	return false
}

// A full history on the request. The inbox lists only stops, unanswered
// reminders and questions whose reminder was not sent within seven days.
// Never show customers a rejected attempt, even in the history.
func (s *Foundation) questionViews(ctx context.Context, p Principal, id, client string, operator bool) (questionHistory, error) {
	var history questionHistory
	if !s.questionsReady(ctx) || p.issuer == previewQuoteIssuer {
		return history, nil
	}
	history.Operator = operator
	rows, err := s.pool.Query(ctx, `SELECT q.id,`+requestCurrentTitle+`,coalesce(q.language,'da'),
 CASE WHEN current_work.active OR h.state='answered' THEN h.state ELSE 'changed' END,h.reason,
 CASE WHEN h.reason='' AND h.state IN ('waiting','answered','escalated','changed') THEN h.question ELSE '' END,
 h.answer,h.event,h.latest,h.asked_at,h.answered_at,n.sent_at IS NOT NULL
 FROM public.portal_question_history() h JOIN portal_requests q ON (q.id,q.client_id)=(h.request_id,h.client_id)`+requestLatestRevision+`
 JOIN portal_memberships m ON (m.issuer,m.subject,m.incarnation)=($1,$2,$3::uuid) AND NOT m.revoked
 LEFT JOIN portal_work_notices n ON n.request_id=h.request_id AND n.event=-h.event AND n.kind='question'
 CROSS JOIN LATERAL (SELECT NOT EXISTS (
    SELECT 1 FROM portal_request_closures c WHERE c.request_id=q.id AND (c.client_subject IS NOT NULL OR h.class<>'maintenance'))
    AND NOT EXISTS (SELECT 1 FROM portal_orders o JOIN portal_order_withdrawals v ON v.order_id=o.id
        WHERE o.client_id=q.client_id AND (o.request_id=q.id OR o.id=q.project_order_id))) current_work(active)
 WHERE (($6 AND m.role='operator' AND (q.id=$4 OR ($4='' AND
      (h.state IN ('escalated','limit','blocked') OR h.state='waiting'
       AND (n.sent_at IS NOT NULL OR h.asked_at<=statement_timestamp()-interval '7 days')))))
 OR (NOT $6 AND m.role='client' AND (q.id,q.client_id)=($4,$5) AND q.client_id=m.client_id
     AND h.question<>'' AND h.reason='' AND h.state IN ('waiting','answered','escalated','changed')
 ))
 AND (current_work.active OR ($6 AND $4<>''))
 AND NOT EXISTS (SELECT 1 FROM portal_workspace_settings w WHERE w.workspace_id=q.client_id AND w.closed_at IS NOT NULL)
 ORDER BY h.event DESC LIMIT CASE WHEN $4='' THEN 100 END`, p.issuer, p.subject, p.membershipIncarnation, id, client, operator)
	if err != nil {
		return history, errTriageStorage
	}
	history.Rows, err = pgx.CollectRows(rows, pgx.RowToStructByPos[questionView])
	if err != nil {
		return questionHistory{}, errTriageStorage
	}
	return history, nil
}

// cspell:words løfte tilbyder ændring driften penge påvirke tjekkes vilkår tilbud godkendelse sikkerheden fortrydes personlige loven

// Only the reason for a stopped question can be displayed. Never include a
// rejected message in a label, link or hidden form field.
func (item questionView) StopReason(lang string) string {
	explanation := map[string][2]string{
		"offer":          {"It offers something new.", "Det er et nyt tilbud."},
		"promise":        {"It makes a promise.", "Det er et løfte."},
		"terms":          {"It changes the agreed terms.", "Det ændrer de aftalte vilkår."},
		"approval":       {"It needs approval.", "Det kræver godkendelse."},
		"unsupported":    {"It asks for something we do not offer.", "Det handler om noget, vi ikke tilbyder."},
		"infrastructure": {"It needs a change to how the site runs.", "Det kræver en ændring i driften af hjemmesiden."},
		"money":          {"It concerns money.", "Det handler om penge."},
		"law":            {"It concerns the law or personal details.", "Det handler om loven eller personlige oplysninger."},
		"security":       {"It could affect security.", "Det kan påvirke sikkerheden."},
		"irreversible":   {"It asks for a change that cannot be undone.", "Det er en ændring, der ikke kan fortrydes."},
		"doubt":          {"Someone needs to check it first.", "Det skal tjekkes først."},
	}[item.Reason]
	if lang == "da" {
		return explanation[1]
	}
	return explanation[0]
}

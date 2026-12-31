package identity

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// The inbox needs only a request link and a reason. The private explanation
// and the decision form stay on the corresponding request.
type inboxStop struct {
	Request, Title, Reason string
	Linked, Task           bool
}

func (stop inboxStop) Label(lang string) string {
	return workStop{Reason: stop.Reason}.Label(lang)
}

// Maintenance can go on after a project is closed, so its stops stay until they are answered.
// A reported problem can also reopen finished work. A stop after closing is new.
func (s *Foundation) readInboxStops(ctx context.Context, p Principal) ([]inboxStop, error) {
	if !s.canAnswerWork(p) || !s.workQueueReady(ctx) {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT q.id,`+requestDisplayTitle+`,s.reason,q.project_order_id IS NOT NULL,s.task<>''
 FROM portal_requests q`+requestLatestRevision+requestApplicationDetails+`
 CROSS JOIN LATERAL public.portal_work_stops(q.id,$1,$2,$3::uuid) s
 WHERE CASE WHEN q.project_order_id IS NOT NULL THEN s.task='' AND $4
            WHEN s.task<>'' THEN $5 ELSE $6 END
 AND (s.task<>'' OR NOT `+projectArchived+` OR EXISTS (
  SELECT 1 FROM public.portal_agent_history(q.id,$1,$2,$3::uuid) h
  JOIN public.portal_project_archives a ON (a.request_id,a.client_id)=(h.project,q.client_id)
  WHERE (h.request_key,h.kind,h.seq)=(q.id,'stop',s.seq) AND h.happened>a.closed_at))
 AND NOT EXISTS (SELECT 1 FROM portal_workspace_settings w WHERE w.workspace_id=q.client_id AND w.closed_at IS NOT NULL)
 ORDER BY s.seq DESC LIMIT 100`, p.issuer, p.subject, p.membershipIncarnation,
		s.stopReady(ctx, true, false), s.stopReady(ctx, false, true), s.stopReady(ctx, false, false))
	if err != nil {
		return nil, errTriageStorage
	}
	stops, err := pgx.CollectRows(rows, pgx.RowToStructByPos[inboxStop])
	if err != nil {
		return nil, errTriageStorage
	}
	return stops, nil
}

func (s *Foundation) inboxStopsCurrent(ctx context.Context, p Principal, stops []inboxStop) bool {
	if len(stops) == 0 {
		return true
	}
	if !s.canAnswerWork(p) || !s.triageReady(ctx) {
		return false
	}
	for _, stop := range stops {
		if !s.stopReady(ctx, stop.Linked, stop.Task) {
			return false
		}
	}
	return true
}

// Answered questions stay in project updates, outside the action list.
func (history questionHistory) Open() []questionView {
	var items []questionView
	for _, item := range history.Rows {
		if item.Paused() {
			items = append(items, item)
		}
	}
	return items
}

// cspell:words hjælp ansvarlige nået påmindelsen grænsen bedt spørgsmål spørgsmålet stoppet
func (item questionView) Attention(lang string) string {
	switch {
	case item.State == "escalated":
		return auditLabel(lang, "Help was requested from the person responsible for this project.", "Der er bedt om hjælp fra den ansvarlige for projektet.")
	case item.State == "blocked":
		return auditLabel(lang, "Question blocked.", "Spørgsmålet blev stoppet.")
	case item.State == "limit":
		return auditLabel(lang, "The agent has reached the limit of three questions.", "Grænsen på tre spørgsmål er nået.")
	case item.Reminded:
		return auditLabel(lang, "Waiting for the customer after the reminder.", "Afventer stadig kundens svar efter påmindelsen.")
	default:
		return auditLabel(lang, "We still need the customer’s answer.", "Vi mangler stadig kundens svar.")
	}
}

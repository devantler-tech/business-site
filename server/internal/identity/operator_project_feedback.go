package identity

import (
	"context"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

const agentProjectFeedbackRead = "projects.feedback.read"

type agentProjectFeedback struct {
	Outcome    projectFeedbackAnswer `json:"outcome"`
	Details    string                `json:"details"`
	ReceivedAt time.Time             `json:"receivedAt"`
}

// agentProgressAnswer is an answer while the project waited for the customer.
type agentProgressAnswer struct {
	Status projectProgressStage `json:"status"`
	agentProjectFeedback
}

type agentProjectFeedbackResponse struct {
	Feedback *agentProjectFeedback `json:"feedback"`
	Answers  []agentProgressAnswer `json:"answers,omitempty"`
}

// visibleProjectFeedback is what the customer answered: to each status, and to the
// delivery, which has no status.
const visibleProjectFeedback = ` FROM (
  SELECT request_id,client_id,'' AS stage,outcome,details,received_at FROM portal_project_feedback
  UNION ALL
  SELECT a.request_id,a.client_id,p.stage,a.outcome,a.details,a.received_at FROM portal_project_progress_answers a
  JOIN portal_project_progress p ON (p.request_id,p.client_id,p.revision)=(a.request_id,a.client_id,a.revision)
 ) f
 WHERE f.request_id=$1 AND NOT EXISTS (
  SELECT 1 FROM portal_workspace_settings s WHERE s.workspace_id=f.client_id AND s.closed_at IS NOT NULL
 )`

// The dispatcher binds the machine token to an exact assigned request and
// audits the read before returning the buffered response.
func (b *browser) readAgentProjectFeedback(ctx context.Context, r *http.Request) (any, error) {
	bound, _ := ctx.Value(operatorAuthorityKey{}).(*operatorAuthority)
	if bound == nil || bound.kind != "agent" || bound.current == nil {
		return nil, ErrDenied
	}
	id := r.PathValue("id")
	if !opaqueRequestID.MatchString(id) || r.URL.RawQuery != "" {
		return nil, errOperatorInput
	}
	setOperatorTarget(ctx, id)
	rows, err := b.foundation.pool.Query(ctx, `SELECT f.stage,f.outcome,f.details,f.received_at`+visibleProjectFeedback+` ORDER BY f.received_at DESC LIMIT 10`, id)
	if err != nil {
		return nil, errTriageStorage
	}
	answers, err := pgx.CollectRows(rows, pgx.RowToStructByPos[agentProgressAnswer])
	if err != nil {
		return nil, errTriageStorage
	}
	if len(answers) == 0 {
		return agentProjectFeedbackResponse{}, nil
	}
	// A workspace closure or purge while the audit is being recorded must
	// also stop a response whose feedback was already read.
	current := bound.current
	bound.current = func(ctx context.Context, query privateResponseQuery) bool {
		var exists bool
		return current(ctx, query) &&
			query.QueryRow(ctx, `SELECT EXISTS (SELECT 1`+visibleProjectFeedback+`)`, id).Scan(&exists) == nil &&
			exists && ctx.Err() == nil
	}
	var response agentProjectFeedbackResponse
	for _, answer := range answers {
		answer.ReceivedAt = answer.ReceivedAt.UTC()
		if answer.Status == "" {
			response.Feedback = &answer.agentProjectFeedback
			continue
		}
		response.Answers = append(response.Answers, answer)
	}
	return response, nil
}

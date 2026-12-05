package identity

import (
	"context"
	"errors"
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

type agentProjectFeedbackResponse struct {
	Feedback *agentProjectFeedback `json:"feedback"`
}

const visibleProjectFeedback = ` FROM portal_project_feedback f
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
	var feedback agentProjectFeedback
	err := b.foundation.pool.QueryRow(ctx, `SELECT f.outcome,f.details,f.received_at`+visibleProjectFeedback,
		id).Scan(&feedback.Outcome, &feedback.Details, &feedback.ReceivedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return agentProjectFeedbackResponse{}, nil
	}
	if err != nil {
		return nil, errTriageStorage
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
	feedback.ReceivedAt = feedback.ReceivedAt.UTC()
	return agentProjectFeedbackResponse{Feedback: &feedback}, nil
}

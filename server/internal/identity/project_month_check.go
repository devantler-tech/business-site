package identity

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// A customer who hasn't said whether a delivery works is asked once, about a month later.
// The project is on the operator's overview for two weeks, and nothing is sent by itself (#2375).
const (
	monthCheckAfter = 30 * 24 * time.Hour
	monthCheckEnds  = 44 * 24 * time.Hour
)

// monthCheckRows lists the projects to ask about, the oldest delivery first. $1 and $2 are the
// operator, $3 their membership, $4 the company workspace, and $5 and $6 the time a delivery was made in.
const monthCheckRows = `SELECT q.id FROM portal_requests q
 JOIN portal_project_handoffs h ON (h.request_id,h.client_id)=(q.id,q.client_id)
 WHERE h.outcome='complete' AND h.verified_at>$5 AND h.verified_at<=$6 AND q.client_id<>$4
 AND NOT ` + projectArchived + `
 AND NOT EXISTS (SELECT 1 FROM portal_orders o WHERE (o.request_id,o.client_id)=(q.id,q.client_id) AND ` + takenOverOrder + `)
 AND NOT EXISTS (SELECT 1 FROM portal_project_feedback f WHERE (f.request_id,f.client_id)=(q.id,q.client_id))
 AND NOT EXISTS (SELECT 1 FROM portal_workspace_settings s WHERE s.workspace_id=q.client_id AND s.closed_at IS NOT NULL)
 AND EXISTS (SELECT 1 FROM portal_memberships m WHERE (m.issuer,m.subject,m.incarnation)=($1,$2,$3::uuid)
  AND m.role='operator' AND NOT m.revoked)
 ORDER BY h.verified_at,q.id COLLATE "C"`

func (s *Foundation) readMonthChecks(ctx context.Context, p Principal) ([]string, error) {
	if !s.operatorProjectProgressReady(ctx) {
		return nil, nil
	}
	now := time.Now()
	rows, err := s.pool.Query(ctx, monthCheckRows, p.issuer, p.subject, p.membershipIncarnation,
		operatorWorkspace, now.Add(-monthCheckEnds), now.Add(-monthCheckAfter))
	if err != nil {
		return nil, errTriageStorage
	}
	projects, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, errTriageStorage
	}
	return projects, s.triageOperator(ctx, p)
}

// MonthCheck says that the project's page shows the text for the customer.
func (p projectProgressPage) MonthCheck() bool {
	if !p.Delivered() || p.Handoff.TakenOver || p.Feedback != nil {
		return false
	}
	age := time.Since(p.Handoff.At)
	return age >= monthCheckAfter && age < monthCheckEnds
}

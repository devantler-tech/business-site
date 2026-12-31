package identity

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// About a month after a delivery the operator writes to the customer once. A customer who hasn't said
// whether it works is asked that (#2375). One who said it does is asked if we may show the project
// (#2383). The project is on the operator's overview for two weeks, and nothing is sent by itself.
const (
	monthCheckAfter = 30 * 24 * time.Hour
	monthCheckEnds  = 44 * 24 * time.Hour
)

type monthCheck struct {
	project string
	works   bool // the customer said so
}

// monthCheckRows lists the projects to ask about, the oldest delivery first. $1 and $2 are the
// operator, $3 their membership, $4 the company workspace, and $5 and $6 the time a delivery was made in.
const monthCheckRows = `SELECT q.id,f.request_id IS NOT NULL FROM portal_requests q
 JOIN portal_project_handoffs h ON (h.request_id,h.client_id)=(q.id,q.client_id)
 LEFT JOIN portal_project_feedback f ON (f.request_id,f.client_id)=(q.id,q.client_id)
 WHERE h.outcome='complete' AND h.verified_at>$5 AND h.verified_at<=$6 AND q.client_id<>$4
 AND NOT ` + projectArchived + `
 AND NOT EXISTS (SELECT 1 FROM portal_orders o WHERE (o.request_id,o.client_id)=(q.id,q.client_id) AND ` + takenOverOrder + `)
 AND (f.request_id IS NULL OR f.outcome='works')
 AND NOT EXISTS (SELECT 1 FROM portal_workspace_settings s WHERE s.workspace_id=q.client_id AND s.closed_at IS NOT NULL)
 AND EXISTS (SELECT 1 FROM portal_memberships m WHERE (m.issuer,m.subject,m.incarnation)=($1,$2,$3::uuid)
  AND m.role='operator' AND NOT m.revoked)
 ORDER BY h.verified_at,q.id COLLATE "C"`

func (s *Foundation) readMonthChecks(ctx context.Context, p Principal) ([]monthCheck, error) {
	if !s.inboxDeliveryReviewReady(ctx) {
		return nil, nil
	}
	now := time.Now()
	rows, err := s.pool.Query(ctx, monthCheckRows, p.issuer, p.subject, p.membershipIncarnation,
		operatorWorkspace, now.Add(-monthCheckEnds), now.Add(-monthCheckAfter))
	if err != nil {
		return nil, errTriageStorage
	}
	checks, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (check monthCheck, err error) {
		err = row.Scan(&check.project, &check.works)
		return check, err
	})
	if err != nil {
		return nil, errTriageStorage
	}
	return checks, s.triageOperator(ctx, p)
}

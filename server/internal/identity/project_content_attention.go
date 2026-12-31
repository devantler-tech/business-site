package identity

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// contentAttentionRows lists the stopped projects that were hosted and whose customer still
// reads that we are checking what the project stored, however long ago it stopped. The inventory function answers only
// the current operator. $1 and $2 are the operator and $3 their membership.
const contentAttentionRows = stoppedCode + `) SELECT l.request,` + requestCurrentTitle + `,'content' FROM (
  SELECT request,max(until) AS until FROM owed GROUP BY request
 ) l JOIN portal_requests q ON q.id=l.request` + requestLatestRevision + `
 CROSS JOIN LATERAL public.portal_operator_project_content_inventory(q.id,q.client_id,$1,$2,NULLIF($3,'')::uuid) i
 WHERE i.status='undecided'
 ORDER BY l.until,l.request COLLATE "C"`

// readContentAttention lists the projects that need an answer, the most urgent first.
func (s *Foundation) readContentAttention(ctx context.Context, p Principal) ([]codeAttention, error) {
	if !s.contentInventoryEnabled(ctx) || !s.projectCodeReady(ctx) {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, contentAttentionRows, p.issuer, p.subject, p.membershipIncarnation)
	if err != nil {
		return nil, errTriageStorage
	}
	projects, err := pgx.CollectRows(rows, pgx.RowToStructByPos[codeAttention])
	if err != nil {
		return nil, errTriageStorage
	}
	return projects, s.triageOperator(ctx, p)
}

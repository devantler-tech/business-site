package identity

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

type hostingNoticeRecipient struct {
	Workspace, Email string
}

// The operator confirms the workspace against the hosted project. The submitted
// URL and the reporter's address never participate in resolving a recipient.
func (s *Foundation) hostingNoticeRecipient(ctx context.Context, operator Principal, name string) (*hostingNoticeRecipient, error) {
	if operator.membershipIncarnation == "" {
		return nil, ErrDenied
	}
	var result hostingNoticeRecipient
	err := s.pool.QueryRow(ctx, `WITH matching AS MATERIALIZED (
 SELECT w.id,COALESCE(ws.display_name,w.id) AS name,ws.closed_at
 FROM portal_workspaces w LEFT JOIN portal_workspace_settings ws ON ws.workspace_id=w.id
 WHERE lower(COALESCE(ws.display_name,w.id))=lower($1) LIMIT 2
 ) SELECT m.name,c.email FROM matching m JOIN portal_contacts c ON c.client_id=m.id
 WHERE (SELECT count(*) FROM matching)=1 AND m.closed_at IS NULL AND c.email_verified
 AND EXISTS (SELECT 1 FROM portal_memberships u WHERE u.client_id=m.id AND u.issuer=$2 AND u.role='client' AND NOT u.revoked)
 AND EXISTS (SELECT 1 FROM portal_requests q
   CROSS JOIN LATERAL public.portal_operator_hosting_coverage(q.id,q.client_id,$2,$3,$4::uuid) h
   WHERE q.client_id=m.id AND h.state IN ('active','cancelled','disputed','ended'))`,
		name, operator.issuer, operator.subject, operator.membershipIncarnation).Scan(&result.Workspace, &result.Email)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, errTriageStorage
	}
	if !contactEmail(result.Email) {
		return nil, nil
	}
	return &result, nil
}

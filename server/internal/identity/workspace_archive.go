package identity

import (
	"context"
	_ "embed"
	"net/http"
	"time"
)

//go:embed workspace_archive.sql
var workspaceArchiveSchema string

const (
	archiveWorkspaceAction = "workspaces.archive"
	reopenWorkspaceAction  = "workspaces.reopen"
)

// archiveWorkspace changes the operator directory only. Ending access is a
// separate, named confirmation with its own billing and collection checks.
func (b *browser) archiveWorkspace(ctx context.Context, r *http.Request) (any, error) {
	actor := humanOperatorAuthority(ctx)
	if actor == nil || actor.principal.viewer != nil {
		return nil, ErrDenied
	}
	var workspace, closed string
	fields := map[string]*string{"workspace": &workspace}
	if actor.action == reopenWorkspaceAction {
		fields["closed"] = &closed
	}
	if decodeOperatorInput(r, nil, fields) != nil || !validCustomerWorkspace(workspace) {
		return nil, errOperatorInput
	}
	var expected *time.Time
	if actor.action == reopenWorkspaceAction {
		t, err := time.Parse(time.RFC3339Nano, closed)
		if err != nil {
			return nil, errOperatorInput
		}
		expected = &t
	}
	setOperatorTarget(ctx, workspace)
	tx, err := b.foundation.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer rollbackProposalWrite(ctx, tx)
	if !b.operatorMutationAllowed(ctx, tx) {
		return nil, ErrDenied
	}
	p := actor.principal
	var changed bool
	err = tx.QueryRow(ctx, `SELECT public.portal_archive_workspace($1,$2,$3::uuid,$4,$5)`,
		p.issuer, p.subject, p.membershipIncarnation, workspace, expected).Scan(&changed)
	if err != nil {
		return nil, err
	}
	if !changed {
		return nil, errOperatorInput
	}
	if !b.operatorMutationAllowed(ctx, tx) {
		return nil, ErrDenied
	}
	return changed, tx.Commit(ctx)
}

// readWorkspaceArchive shows the first project to finish before closing.
// The write uses the same predicate again under the project and workspace locks.
func (b *browser) readWorkspaceArchive(ctx context.Context, page *managementPage, workspace string) error {
	tx, err := b.foundation.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	err = tx.QueryRow(ctx, `SELECT
 (SELECT archived_at FROM portal_workspace_archives WHERE workspace_id=$1),
 coalesce(q.id,''),coalesce(q.reason,''),
 EXISTS (SELECT 1 FROM portal_orders o WHERE o.client_id=$1 AND (`+activeWorkspaceBilling+`))
 FROM (SELECT 1) seed LEFT JOIN LATERAL (
   SELECT r.id,public.portal_project_close_reason(r.id) AS reason
   FROM portal_requests r WHERE r.client_id=$1 AND r.project_order_id IS NULL
     AND public.portal_project_close_reason(r.id) IS DISTINCT FROM ''
   ORDER BY r.submitted_at,r.id LIMIT 1
 ) q ON true`, workspace).Scan(&page.ArchivedAt, &page.OpenProject, &page.CloseReason, &page.BillingActive)
	if err == nil && !page.BillingActive && page.OpenProject == "" {
		page.CodeOwed, err = b.foundation.codeStillOwed(ctx, tx, workspace)
	}
	return err
}

func (page managementPage) ArchiveTime() string {
	return page.ArchivedAt.UTC().Format(time.RFC3339Nano)
}

package identity

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

func (b *browser) readWorkspacePurge(ctx context.Context, page *managementPage, workspace string) error {
	if !validCustomerWorkspace(workspace) {
		return errOperatorInput
	}
	closed, err := b.closedWorkspaces(ctx, workspace, "", nil, 1, 0)
	if err != nil {
		return err
	}
	if len(closed) != 1 {
		return errOperatorInput
	}
	setOperatorTarget(ctx, workspace)
	page.View, page.Intro = "purge-confirm", ""
	page.Title = closed[0].Name
	page.Purge = &closed[0]
	if page.Purge.PurgeState == "eligible" {
		projects, token, err := b.workspaceDeletionProjects(ctx, b.foundation.pool, workspace)
		if err != nil {
			return err
		}
		page.Purge.ManualRecovery = len(projects) > 0 && b.foundation.customerDeletionJournal == nil
		if len(projects) > 0 && token == "" && !workspaceRequestsOnly(projects) {
			page.Purge.PurgeState = "records"
		}
		page.Purge.Projects, page.Purge.ProjectToken = projects, token
	}
	return nil
}

func (b *browser) purgeClosedWorkspace(ctx context.Context, r *http.Request) (any, error) {
	authority := humanOperatorAuthority(ctx)
	if authority == nil {
		return nil, ErrDenied
	}
	var workspace, confirmation, closed, reason, projects string
	fields := map[string]*string{"workspace": &workspace, "confirm": &confirmation, "closed": &closed, "reason": &reason, "projects": &projects}
	if err := decodeOperatorInput(r, nil, fields); err != nil || !validCustomerWorkspace(workspace) ||
		confirmation == "" || (reason != "test" && reason != "request") {
		return nil, errOperatorInput
	}
	expected, err := time.Parse(time.RFC3339Nano, closed)
	if err != nil {
		return nil, errOperatorInput
	}
	setOperatorTarget(ctx, workspace)
	tx, err := b.foundation.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockDeletion(ctx, tx, nil, workspace); err != nil {
		return nil, err
	}
	selection, token, err := b.workspaceDeletionProjects(ctx, tx, workspace)
	if err != nil {
		return nil, err
	}
	if token != projects || len(selection) > 0 && token == "" && !workspaceRequestsOnly(selection) {
		return nil, errOperatorInput
	}
	if err = lockWorkspace(ctx, tx, workspace); err != nil {
		return nil, err
	}
	var name string
	err = tx.QueryRow(ctx, `SELECT COALESCE(display_name,workspace_id) FROM portal_workspace_settings
 WHERE workspace_id=$1 AND closed_at=$2`, workspace, expected).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && name != confirmation {
		return nil, errOperatorInput
	}
	if err != nil {
		return nil, err
	}
	if !b.operatorMutationAllowed(ctx, tx) {
		return nil, ErrDenied
	}
	var records []ProjectRemoval
	p, chosen := authority.principal, make(map[string]string, len(selection))
	for _, item := range selection {
		if item.Reason != "not-closed" {
			chosen[item.ID] = item.Token
			continue
		}
		// The original purge deletes these never-ordered requests itself.
		// The review above locked their roots. Include them in recovery too.
		records = append(records, ProjectRemoval{Request: item.ID, Workspace: workspace, CreatedAt: item.Submitted.UTC(),
			Issuer: p.issuer, Subject: p.subject, Incarnation: p.membershipIncarnation})
	}
	if len(chosen) > 0 {
		closedProjects, err := b.prepareProjectDeletion(ctx, tx, chosen)
		if err != nil {
			return nil, err
		}
		records = append(records, closedProjects...)
	}
	var deleted bool
	if err = tx.QueryRow(ctx, `SELECT public.portal_purge_closed_workspace($1,$2,$3,$4,$5)`,
		workspace, expected, authority.principal.issuer, authority.principal.subject, reason).Scan(&deleted); err != nil {
		return nil, err
	}
	if !deleted {
		return nil, errOperatorInput
	}
	if !b.operatorMutationAllowed(ctx, tx) {
		return nil, ErrDenied
	}
	if len(records) > 0 {
		return map[string]bool{"deleted": true}, b.commitProjectDeletion(ctx, tx, records, b.foundation.ready)
	}
	return map[string]bool{"deleted": true}, tx.Commit(ctx)
}

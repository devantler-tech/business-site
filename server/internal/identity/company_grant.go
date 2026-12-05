package identity

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// GrantCompanyWorkspace records the exact company approval through the
// migration role. The runtime login has no write access to this grant.
func GrantCompanyWorkspace(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	if err := lockWorkspace(ctx, tx, operatorWorkspace); err != nil {
		return err
	}
	var workspace string
	if err := tx.QueryRow(ctx, `SELECT client_id FROM portal_memberships
 WHERE client_id=$1 AND role='operator' AND NOT revoked
 ORDER BY issuer,subject LIMIT 1 FOR SHARE`, operatorWorkspace).Scan(&workspace); err != nil {
		return err
	}
	open, err := workspaceOpen(ctx, tx, workspace)
	if err != nil {
		return err
	}
	if !open {
		return ErrDenied
	}
	if _, err := tx.Exec(ctx, "INSERT INTO portal_workspaces(id) VALUES ($1) ON CONFLICT DO NOTHING", workspace); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO portal_internal_funding_workspaces(workspace_id) VALUES ($1) ON CONFLICT DO NOTHING", workspace); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

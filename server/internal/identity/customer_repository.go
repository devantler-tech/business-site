package identity

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/devantler-tech/business-site/server/internal/repository"
)

var (
	errRepositoryTaken   = errors.New("the repository is connected to another workspace")
	errRepositoryStorage = errors.New("repository connections unavailable")
)

// customerRepository is one connected repository. GitHub's numbers stay the same when a name changes.
type customerRepository struct {
	AppID, InstallationID, OwnerID, RepositoryID int64
}

// repositoryMember is a condition that the membership $4 of the person $1,$2 in the open
// workspace $3 is valid now. It is the membership they signed in with.
const repositoryMember = `EXISTS (SELECT 1 FROM portal_memberships m
 WHERE m.issuer=$1 AND m.subject=$2 AND m.client_id=$3::text AND m.incarnation::text=$4 AND m.role='client' AND NOT m.revoked
 AND NOT EXISTS (SELECT 1 FROM portal_workspace_settings w WHERE w.workspace_id=m.client_id AND w.closed_at IS NOT NULL))`

// connectRepository stores a repository that GitHub just confirmed for this person. It replaces the
// workspace's own connection to the same repository, and refuses one that belongs to another workspace.
func (s *Foundation) connectRepository(ctx context.Context, p Principal, workspace string, chosen customerRepository) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return errRepositoryStorage
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := endOwnRepository(ctx, tx, p, workspace, chosen.RepositoryID); err != nil {
		return err
	}
	// An invitation from the command line makes a membership, but no workspace row.
	if _, err := tx.Exec(ctx, `INSERT INTO portal_workspaces(id) VALUES($1) ON CONFLICT DO NOTHING`, workspace); err != nil {
		return errRepositoryStorage
	}
	saved, err := tx.Exec(ctx, `INSERT INTO portal_repository_connections(repository_id,owner_id,installation_id,app_id,client_id)
 SELECT $5::bigint,$6::bigint,$7::bigint,$8::bigint,$3 WHERE `+repositoryMember+` ON CONFLICT (repository_id) DO NOTHING`,
		p.issuer, p.subject, workspace, p.membershipIncarnation, chosen.RepositoryID, chosen.OwnerID, chosen.InstallationID, chosen.AppID)
	if err != nil {
		return errRepositoryStorage
	}
	if saved.RowsAffected() != 1 {
		return errRepositoryTaken
	}
	if err := tx.Commit(ctx); err != nil {
		return errRepositoryStorage
	}
	return nil
}

// disconnectRepository ends the workspace's access to a repository. It is no error when there is none.
func (s *Foundation) disconnectRepository(ctx context.Context, p Principal, workspace string, repositoryID int64) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return endOwnRepository(ctx, tx, p, workspace, repositoryID)
	})
}

// endOwnRepository deletes the workspace's connection. Anybody but a current member is denied.
func endOwnRepository(ctx context.Context, tx pgx.Tx, p Principal, workspace string, repositoryID int64) error {
	// An agent that looks at the portal changes nothing.
	if p.viewer != nil {
		return ErrDenied
	}
	var member bool
	err := tx.QueryRow(ctx, `WITH member AS (SELECT `+repositoryMember+` AS allowed),
 ended AS (DELETE FROM portal_repository_connections c USING member
  WHERE member.allowed AND c.repository_id=$5 AND c.client_id=$3)
 SELECT allowed FROM member`, p.issuer, p.subject, workspace, p.membershipIncarnation, repositoryID).Scan(&member)
	if err != nil {
		return errRepositoryStorage
	}
	if !member {
		return ErrDenied
	}
	return nil
}

// connectedRepositories lists what the workspace has connected, the oldest first.
func (s *Foundation) connectedRepositories(ctx context.Context, p Principal, workspace string) ([]customerRepository, error) {
	rows, err := s.pool.Query(ctx, `SELECT app_id,installation_id,owner_id,repository_id FROM portal_repository_connections
 WHERE client_id=$3 AND `+repositoryMember+` ORDER BY connected_at,repository_id`, p.issuer, p.subject, workspace, p.membershipIncarnation)
	if err != nil {
		return nil, errRepositoryStorage
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[customerRepository])
	if err != nil {
		return nil, errRepositoryStorage
	}
	return found, nil
}

// endRepositoryAccess applies a verified message from GitHub, once. It can only delete connections.
// When the message asks for a new look at an installation, the caller reads GitHub itself.
//
// Messages can arrive late, so one can also end a connection that was made after it was sent. The
// customer then connects again. The other way round, access would stay that GitHub has taken away.
func (s *Foundation) endRepositoryAccess(ctx context.Context, message repository.InstallationWebhook) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// GitHub sends a message again for a few days at most.
		if _, err := tx.Exec(ctx, `DELETE FROM portal_repository_messages WHERE handled_at<clock_timestamp()-interval '30 days'`); err != nil {
			return err
		}
		first, err := tx.Exec(ctx, `INSERT INTO portal_repository_messages(id) VALUES($1) ON CONFLICT DO NOTHING`, message.DeliveryID)
		if err != nil || first.RowsAffected() == 0 {
			return err
		}
		if message.RevokedInstallationID != 0 {
			if _, err := tx.Exec(ctx, `DELETE FROM portal_repository_connections WHERE installation_id=$1`, message.RevokedInstallationID); err != nil {
				return err
			}
		}
		for _, ended := range message.RevokedRepositories {
			if _, err := tx.Exec(ctx, `DELETE FROM portal_repository_connections
 WHERE repository_id=$1 AND $2::bigint IN (0,installation_id) AND $3::bigint IN (0,owner_id)`,
				ended.RepositoryID, ended.InstallationID, ended.PreviousOwnerID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return errRepositoryStorage
	}
	return nil
}

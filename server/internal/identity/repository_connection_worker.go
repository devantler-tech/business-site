package identity

import (
	"context"

	"github.com/devantler-tech/business-site/server/internal/repository"
	"github.com/jackc/pgx/v5"
)

const repositoryCheckRunLock = 1869820544

type repositoryCheckApp interface {
	AppID() int64
	VerifyIdentity(context.Context, int64) error
	ConnectionActive(context.Context, int64, repository.Connection) (bool, error)
}

type repositoryCheckTarget struct {
	Installation, Owner, Repository int64
	Version                         string
}

// RunRepositoryChecks reconciles saved connections outside customer requests.
// All replicas can wake up, but only one attempts the check per App and UTC day.
func (s *Foundation) RunRepositoryChecks(ctx context.Context) {
	runEveryFiveMinutes(ctx, "portal: repository checks did not finish", s.checkRepositoryConnections)
}

func (s *Foundation) checkRepositoryConnections(ctx context.Context) error {
	app, ok := s.repositories.(repositoryCheckApp)
	if !ok || !s.repositoriesReady(ctx) {
		return nil
	}
	appID := app.AppID()
	if appID <= 0 {
		return nil
	}

	return s.withRunLock(ctx, repositoryCheckRunLock, func(conn *pgx.Conn) error {
		saved, err := conn.Exec(ctx, `INSERT INTO portal_repository_check_days(app_id) VALUES($1) ON CONFLICT DO NOTHING`, appID)
		if err != nil {
			return errTriageStorage
		}
		if saved.RowsAffected() == 0 {
			return nil
		}

		rows, err := conn.Query(ctx, `SELECT installation_id,owner_id,repository_id,xmin::text
 FROM portal_repository_connections WHERE app_id=$1 ORDER BY repository_id`, appID)
		if err != nil {
			return errTriageStorage
		}
		targets, err := pgx.CollectRows(rows, pgx.RowToStructByPos[repositoryCheckTarget])
		if err != nil {
			return errTriageStorage
		}
		if len(targets) == 0 || !s.repositoriesReady(ctx) {
			return nil
		}
		if err := app.VerifyIdentity(ctx, appID); err != nil {
			return err
		}

		var ended []repositoryCheckTarget
		for _, target := range targets {
			if !s.repositoriesReady(ctx) {
				return nil
			}
			var current bool
			if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM portal_repository_connections
 WHERE repository_id=$1 AND app_id=$2 AND xmin::text=$3)`, target.Repository, appID, target.Version).Scan(&current); err != nil {
				return errTriageStorage
			}
			if !current {
				continue
			}
			active, err := app.ConnectionActive(ctx, appID, repository.Connection{
				Installation: target.Installation, Owner: target.Owner, ID: target.Repository,
			})
			if err != nil {
				return err
			}
			if !active {
				ended = append(ended, target)
			}
		}

		if len(ended) == 0 || !s.repositoriesReady(ctx) {
			return nil
		}
		return expireRepositoryConnections(ctx, conn, appID, ended)
	})
}

// Apply the complete sweep together. The row version keeps a newly made
// connection safe even when its App, owner, installation and repository agree.
func expireRepositoryConnections(ctx context.Context, conn *pgx.Conn, appID int64, ended []repositoryCheckTarget) error {
	err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		for _, target := range ended {
			if _, err := tx.Exec(ctx, `DELETE FROM portal_repository_connections
 WHERE repository_id=$1 AND app_id=$2 AND xmin::text=$3`, target.Repository, appID, target.Version); err != nil {
				return errTriageStorage
			}
		}
		return nil
	})
	if err != nil {
		return errTriageStorage
	}
	return nil
}

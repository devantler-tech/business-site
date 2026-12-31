package identity

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// A worker can take a first turn just before the renewal. Wait for any such
// claim to commit before checking the lease history, including released turns.
// The retention job can read this history. The web role cannot.
func closeWaitingFeatures(ctx context.Context, tx pgx.Tx, now time.Time) error {
	// A closure references the request. As in a purge, take its lock before
	// the lease slot. A new customer or project can wait for the next pass.
	const candidates = ` FROM portal_requests q JOIN hosting h ON (h.order_id,h.client_id)=(q.project_order_id,q.client_id)
 WHERE h.ends_at <= $1
 AND NOT EXISTS (SELECT 1 FROM portal_request_closures c WHERE c.request_id=q.id)
 AND NOT EXISTS (SELECT 1 FROM portal_work_leases l WHERE (l.request_id,l.client_id)=(q.id,q.client_id) AND l.class='pace')`
	var clients []string
	if err := tx.QueryRow(ctx, `WITH `+projectHosting+` SELECT ARRAY(SELECT DISTINCT q.client_id`+candidates+`)`, now).Scan(&clients); err != nil {
		return errTriageStorage
	}
	if len(clients) == 0 {
		return nil
	}
	if locked, err := lockWorkspaceProjects(ctx, tx, clients...); err != nil || !locked {
		return err
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM portal_work_lease_slot WHERE singleton FOR UPDATE`); err != nil {
		return errTriageStorage
	}
	_, err := tx.Exec(ctx, `WITH `+projectHosting+`
 INSERT INTO portal_request_closures(request_id,client_id,ended_project_order,closed_at)
 SELECT q.id,q.client_id,q.project_order_id,h.ends_at`+candidates+`
 AND q.client_id=ANY($2) ON CONFLICT(request_id) DO NOTHING`, now, clients)
	if err != nil {
		return errTriageStorage
	}
	return nil
}

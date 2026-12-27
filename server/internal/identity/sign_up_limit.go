package identity

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

const signUpRequestLimit = 3

var errSignUpRequestLimit = errors.New("the new workspace has reached its open request limit")

// checkSignUpRequestLimit keeps a workspace that a customer opened, and that never had an
// order, from filling the operator's inbox. The first order ends the limit by itself. It
// holds the workspace's admission lock through commit, and a retry keeps its receipt.
func checkSignUpRequestLimit(ctx context.Context, tx pgx.Tx, client, key string) error {
	if err := lockRequestIntake(ctx, tx, client); err != nil {
		return err
	}
	var full bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM portal_workspace_settings w WHERE w.workspace_id=$1 AND w.signed_up_at IS NOT NULL)
 AND NOT EXISTS (SELECT 1 FROM portal_orders o WHERE o.client_id=$1)
 AND NOT EXISTS (SELECT 1 FROM portal_requests r WHERE r.client_id=$1 AND r.submission_key=$2)
 AND (SELECT count(*) FROM portal_requests q WHERE q.client_id=$1
   AND NOT EXISTS (SELECT 1 FROM portal_request_closures c WHERE (c.request_id,c.client_id)=(q.id,q.client_id))) >= $3`,
		client, key, signUpRequestLimit).Scan(&full)
	if err != nil {
		return errTriageStorage
	}
	if full {
		return errSignUpRequestLimit
	}
	return nil
}

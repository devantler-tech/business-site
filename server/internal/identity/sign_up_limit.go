package identity

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

const signUpRequestLimit = 3

var errSignUpRequestLimit = errors.New("the new workspace has reached its open request limit")

// newCustomer finds a workspace that a customer opened and that never had an order.
func newCustomer(workspace string) string {
	return `(EXISTS (SELECT 1 FROM portal_workspace_settings opened WHERE opened.workspace_id=` + workspace + ` AND opened.signed_up_at IS NOT NULL)
 AND NOT EXISTS (SELECT 1 FROM portal_orders placed WHERE placed.client_id=` + workspace + `))`
}

// checkSignUpRequestLimit keeps a new customer from filling the operator's inbox. The first order ends
// the limit by itself. It holds the workspace's admission lock through commit, and a retry
// keeps its receipt.
func checkSignUpRequestLimit(ctx context.Context, tx pgx.Tx, client, key string) error {
	if err := lockRequestIntake(ctx, tx, client); err != nil {
		return err
	}
	var full bool
	err := tx.QueryRow(ctx, `SELECT `+newCustomer("$1")+`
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

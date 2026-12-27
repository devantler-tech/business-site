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
// the limit by itself. Projects that the operator started for the customer do not count. It holds the
// workspace's admission lock through commit, and a retry keeps its receipt.
func checkSignUpRequestLimit(ctx context.Context, tx pgx.Tx, client, key string) error {
	return refuseFullIntake(ctx, tx, errSignUpRequestLimit, `SELECT `+newCustomer("$1")+`
 AND NOT EXISTS (SELECT 1 FROM portal_requests r WHERE r.client_id=$1 AND r.submission_key=$2)
 AND (SELECT count(*) FROM portal_requests q WHERE q.client_id=$1 AND NOT q.started_by_operator
   AND NOT EXISTS (SELECT 1 FROM portal_request_closures c WHERE (c.request_id,c.client_id)=(q.id,q.client_id))) >= $3`,
		client, key, signUpRequestLimit)
}

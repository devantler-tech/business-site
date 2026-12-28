package identity

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// KnownPeople returns the email addresses the portal knows, in lower case. An address is true
// when its workspace accepted an offer or placed an order, and false when it agreed on nothing.
// The address an order was confirmed to counts as well, because a customer can change theirs.
func KnownPeople(ctx context.Context, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}) (map[string]bool, error) {
	rows, err := db.Query(ctx, `SELECT lower(address),bool_or(agreed) FROM (
 SELECT unnest(ARRAY[c.email,c.invoice_email]) AS address,
  EXISTS (SELECT 1 FROM portal_orders o WHERE o.client_id=c.client_id)
  OR EXISTS (SELECT 1 FROM portal_proposal_acceptances a WHERE a.client_id=c.client_id) AS agreed
 FROM portal_contacts c
 UNION ALL SELECT recipient,true FROM portal_mail_outbox) person WHERE address<>'' GROUP BY 1`)
	if err != nil {
		return nil, ErrDenied
	}
	known := map[string]bool{}
	var address string
	var agreed bool
	if _, err := pgx.ForEachRow(rows, []any{&address, &agreed}, func() error {
		known[address] = agreed
		return nil
	}); err != nil {
		return nil, ErrDenied
	}
	return known, nil
}

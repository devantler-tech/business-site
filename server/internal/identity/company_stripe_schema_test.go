package identity

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestCompanyStripeTablesRejectAnOrdinaryCustomerOrder(t *testing.T) {
	b, order := seedEveryRelation(t)
	ctx := t.Context()
	const insert = `INSERT INTO portal_company_stripe_checkouts
 (session_id, order_id, purpose, attempt, checkout_url, expected_minor, expires_at)
 VALUES ($1,$2,'one-time',1,'https://checkout.stripe.com/c/pay/cs_test_fixture',299500,clock_timestamp()+interval '1 hour')`
	const intent = `INSERT INTO portal_company_stripe_checkout_intents
 (order_id,purpose,attempt,stripe_key,selection,expected_minor) VALUES($1,'one-time',1,$2,'{}',299500)`
	for _, control := range []struct {
		query string
		args  []any
		code  string
	}{
		{insert, []any{"cs_test_fixture", order}, "23503"},
		{insert, []any{"cs_live_fixture", order}, "23514"},
		{intent, []any{order, "portal-company-" + secret()}, "23503"},
	} {
		_, err := b.pool.Exec(ctx, control.query, control.args...)
		var refused *pgconn.PgError
		if !errors.As(err, &refused) || refused.Code != control.code {
			t.Fatalf("checkout was not refused by its workspace or Stripe mode constraint: %v", err)
		}
	}
}

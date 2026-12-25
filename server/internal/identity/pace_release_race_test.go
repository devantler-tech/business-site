package identity

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// The operator releases one text while the customer sends another. In either order,
// nobody may be given the text that the operator has not read.
func TestWorkLeasePaceReleaseMeetsAnEdit(t *testing.T) {
	for _, first := range []string{"edit", "release", "together"} {
		t.Run(first, func(t *testing.T) {
			q := newPaceQueueFixture(t)
			feature := q.feature(t, q.paceCustomer(t, "fictional-customer", "slow", 50_000), time.Now().Add(-time.Hour))
			var incarnation string
			if err := q.owner.QueryRow(t.Context(), `SELECT incarnation::text FROM portal_memberships WHERE client_id='fictional-customer' AND role='client'`).Scan(&incarnation); err != nil {
				t.Fatal(err)
			}
			seen := q.latest(t, feature, nil)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			edit := func(tx pgx.Tx) error {
				return appendRequestRevision(ctx, tx, "fictional-customer", incarnation, projectRequest{
					ID: feature, Key: secret(), Product: "website", Title: "Fictional feature", Brief: "Another fictional brief",
				})
			}
			var word string
			release := func(tx pgx.Tx) error {
				return tx.QueryRow(ctx, `SELECT public.portal_release_pace_feature($1,$2,$3,$4::uuid,$5,0,$6)`,
					feature, q.operator.issuer, q.operator.subject, q.operator.membershipIncarnation, seen, secret()).Scan(&word)
			}
			run := func(write func(pgx.Tx) error) <-chan error {
				done := make(chan error, 1)
				go func() { done <- pgx.BeginFunc(ctx, q.pool, write) }()
				return done
			}

			var results []<-chan error
			switch first {
			case "edit":
				results = append(results, q.holding(ctx, t, edit, func() { results = append(results, run(release)) }))
			case "release":
				results = append(results, q.holding(ctx, t, release, func() { results = append(results, run(edit)) }))
			default:
				results = append(results, run(edit), run(release))
			}
			for _, result := range results {
				if err := <-result; err != nil {
					t.Fatal(err)
				}
			}
			if word != "recorded" && (word != "conflict" || first != "together") {
				t.Fatalf("the release answered %q", word)
			}
			q.idle(t, "a text that the operator has not read")
			q.releaseFeature(t, "conflict", feature, 0)
			q.releaseFeature(t, "recorded", feature, 1)
			if lease := q.claims(t, feature, ""); lease.Brief != "Another fictional brief" {
				t.Fatalf("the worker was given %q", lease.Brief)
			}
		})
	}
}

// holding makes one write, lets the other finish or wait, and only then commits the first.
func (q *queueFixture) holding(ctx context.Context, t *testing.T, write func(pgx.Tx) error, meanwhile func()) <-chan error {
	t.Helper()
	tx := beginFixtureTransaction(ctx, t, q.pool)
	if err := write(tx); err != nil {
		t.Fatal(err)
	}
	meanwhile()
	// Long enough for the other side to finish when no lock stops it.
	select {
	case <-time.After(300 * time.Millisecond):
	case <-ctx.Done():
	}
	done := make(chan error, 1)
	done <- tx.Commit(ctx)
	return done
}

// A company in another EU country pays without VAT and a private customer there pays
// Danish VAT. The same Pace must be worth the same to both, and to a Danish customer.
func TestWorkFundingPacePriceInOtherEUCountries(t *testing.T) {
	const fields = `vat_country='DE',vat_number='DE123456789',vat_name='Fictional GmbH',vat_checked_at=placed_at,vat_check_reference='WAPI-FIXTURE'`
	for name, c := range map[string]struct {
		set        string
		base, unit int64
		net        bool
	}{
		"danish":     {`collection='card'`, 9_900, 50_000, false},
		"eu-private": {`collection='card',vat_treatment='eu-private',vat_country='DE'`, 9_900, 50_000, false},
		"eu-reverse": {`collection='card',vat_treatment='eu-reverse',` + fields, 7_920, 40_000, true},
	} {
		t.Run(name, func(t *testing.T) {
			q := newPaceQueueFixture(t)
			order := q.paceCustomer(t, "fictional-customer", "slow", 50_000)
			feature := q.feature(t, order, time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC))
			fixtureExec(t, q.owner, `UPDATE portal_orders SET monthly_minor=$2::bigint,`+c.set+` WHERE id=$1`, order, c.base+c.unit)
			fixtureExec(t, q.owner, `UPDATE portal_order_addons SET unit_minor=$2 WHERE order_id=$1`, order, c.unit)
			gross, vat := c.base+c.unit, int64(0)
			if !c.net {
				vat = gross / 5
			}
			fixtureExec(t, q.owner, `INSERT INTO portal_order_charges(order_id,period,identity,gross_minor,net_minor,vat_minor,state,provider_ref,settled_at)
 VALUES($1,$2,'portal-'||$1||'-'||$2,$3,$4,$5,'settled','fictional-payment',to_date($2,'YYYY-MM')+interval '1 day')`, order, "2026-05", gross, gross-vat, vat)
			var facts queuedPace
			if err := q.pool.QueryRow(t.Context(), `SELECT tier,price_minor,net,paid_since,month,worked FROM public.portal_pace_work_facts($1,$2)`, feature, time.Date(2026, 5, 20, 12, 0, 0, 0, time.UTC)).
				Scan(&facts.tier, &facts.price, &facts.net, &facts.paid, &facts.month, &facts.used); err != nil {
				t.Fatal(err)
			}
			if got := facts.funding(); got.Name != "slow" || got.NetMinor != 40_000 || *facts.price != c.unit || *facts.net != c.net {
				t.Errorf("%s in %s costs %d, %d without VAT", got.Name, got.Month, *facts.price, got.NetMinor)
			}
		})
	}
}

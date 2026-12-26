package identity

import (
	"context"
	"errors"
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
				return tx.QueryRow(ctx, `SELECT public.portal_release_pace_feature($1,$2,$3,$4::uuid,$5,0,$6,'unchanged')`,
					feature, q.operator.issuer, q.operator.subject, q.operator.membershipIncarnation, seen, secret()).Scan(&word)
			}
			// The first write stays open until the second has been committed.
			overlap := func(first, second func(pgx.Tx) error) {
				tx := beginFixtureTransaction(ctx, t, q.pool)
				if err := first(tx); err != nil {
					t.Fatal(err)
				}
				if err := pgx.BeginFunc(ctx, q.pool, second); err != nil {
					t.Fatal(err)
				}
				if err := tx.Commit(ctx); err != nil {
					t.Fatal(err)
				}
			}

			switch first {
			case "edit":
				overlap(edit, release)
			case "release":
				overlap(release, edit)
			default:
				edited := make(chan error, 1)
				go func() { edited <- pgx.BeginFunc(ctx, q.pool, edit) }()
				released := pgx.BeginFunc(ctx, q.pool, release)
				if err := errors.Join(released, <-edited); err != nil {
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

// A selection overtaken by an edit must start again. Once the claim holds the
// queue revision, the edit waits for it and invalidates the next renewal.
func TestWorkLeasePaceClaimMeetsAnEdit(t *testing.T) {
	for _, step := range []struct {
		name, query string
		at          int32
	}{
		{"edit first", "portal_work_candidates($1)", 1},
		{"claim first", "SELECT public.portal_claim_work(", 2},
	} {
		t.Run(step.name, func(t *testing.T) {
			q := newPaceQueueFixture(t)
			order := q.paceCustomer(t, "fictional-customer", "slow", 50_000)
			feature := q.feature(t, order, time.Now().Add(-time.Hour))
			q.releaseFeature(t, "recorded", feature, 0)
			client := authenticateExistingMember(t, q.browserFixture, "client-of-fictional-customer")
			draft := projectRequest{
				ID: feature, Key: secret(), Product: "website", Title: "Edited feature", Brief: "Edited brief",
			}
			ctx := raceContext(t)
			blocked, resume := q.pause(t, step.query, step.at)
			claim := q.claimLater(ctx, q.worker, secret(), admitted)
			reached(t, blocked, claim)
			edit := func() error { return q.svc.persistRequestRevision(ctx, client, draft, nil) }
			if step.at == 1 {
				if err := edit(); err != nil {
					t.Fatal(err)
				}
				resume()
				if got := <-claim; got.err != nil || got.lease != nil {
					t.Fatalf("the outdated selection returned %+v: %v", got.lease, got.err)
				}
				q.idle(t, "an edited feature awaiting another review")
				q.releaseFeature(t, "recorded", feature, 1)
				if got := q.claims(t, feature, ""); got.Brief != draft.Brief || got.Title != draft.Title {
					t.Fatal("the next selection did not serve the newly released revision")
				}
				return
			}

			edited := make(chan error, 1)
			go func() { edited <- edit() }()
			q.waiting(ctx, t, 1)
			resume()
			got := <-claim
			if err := errors.Join(got.err, <-edited); err != nil {
				t.Fatal(err)
			}
			if got.lease == nil || got.lease.Request != feature ||
				got.lease.Title != "Fictional feature" || got.lease.Brief != "Fictional brief" {
				t.Fatalf("the claim did not keep the released text: %+v", got.lease)
			}
			q.refuses(t, "an edit committed after selection", workStopped, got.lease)
		})
	}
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

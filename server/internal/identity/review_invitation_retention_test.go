package identity

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/jackc/pgx/v5"
)

// The nightly job deletes both kinds of entry on a sign-in's last day, and keeps
// them for everybody who can still use the portal or be invited back in time.
func TestRetentionPurgesReviewInvitationsOnASignInsLastDay(t *testing.T) {
	pool := fixtureDB(t)
	owner := migrationDB(t)
	ctx := t.Context()
	var now time.Time
	if err := pool.QueryRow(ctx, "SELECT now()").Scan(&now); err != nil {
		t.Fatal(err)
	}
	today := now.In(copenhagen)
	noon := time.Date(today.Year(), today.Month(), today.Day(), 12, 0, 0, 0, copenhagen)
	subject := func(id string) string { return customeridentity.DexSubject(id, customeridentity.ZitadelConnectorID) }
	member := func(id, workspace, role string, suspended bool) {
		fixtureExec(t, pool, `INSERT INTO portal_memberships(issuer,subject,client_id,role,revoked) VALUES($1,$2,$3,$4,$5)`,
			retentionIssuer, subject(id), workspace, role, suspended)
	}
	invite := func(id string, offset int) {
		fixtureExec(t, pool, `INSERT INTO portal_invitations(token_digest,issuer,subject,client_id,role,expires_at) VALUES($1,$2,$3,'client-b','client',$4)`,
			digest(secret()), retentionIssuer, subject(id), noon.AddDate(0, 0, offset))
	}
	// The sign-in's last day is 30 days after its owner left.
	left := func(id string, offset int) {
		member(id, "client-a", "client", false)
		if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			var prior string
			if err := tx.QueryRow(ctx, `DELETE FROM portal_memberships WHERE issuer=$1 AND subject=$2 RETURNING incarnation::text`,
				retentionIssuer, subject(id)).Scan(&prior); err != nil {
				return err
			}
			return recordClosedCustomerAccounts(ctx, tx, retentionIssuer, "client-a", []string{prior})
		}); err != nil {
			t.Fatal(err)
		}
		fixtureExec(t, owner, `UPDATE portal_customer_account_closures c SET closed_at=$2::timestamptz,remove_by=$2::timestamptz+interval '720 hours'
 FROM portal_membership_transitions h WHERE h.incarnation=c.membership_event AND h.subject=$1`, subject(id), noon.AddDate(0, 0, offset))
		fixtureExec(t, owner, `UPDATE portal_membership_transitions SET recorded_at=$2 WHERE subject=$1`, subject(id), noon.AddDate(0, 0, offset))
	}
	left("gone", -45)
	left("last-day", -30)
	invite("never-came", -31)
	left("day-before", -28)
	left("back", -45)
	member("back", "client-b", "client", false)
	left("invited-again", -45)
	invite("invited-again", 2)
	member("member", "client-a", "client", false)
	member("suspended", "client-a", "client", true)
	member("operator", operatorWorkspace, "operator", false)
	// Somebody who was also staff is never on the list of sign-ins to delete.
	left("past-staff", -45)
	member("past-staff", operatorWorkspace, "operator", false)
	fixtureExec(t, pool, `DELETE FROM portal_memberships WHERE subject=$1`, subject("past-staff"))
	everybody := []string{"back", "day-before", "gone", "invited-again", "last-day", "member", "never-came", "operator", "past-staff", "suspended", "unknown"}
	for _, id := range everybody {
		fixtureExec(t, owner, `INSERT INTO portal_review_invitation_queue(issuer,subject,verified_at) VALUES($1,$2,now())`, retentionIssuer, subject(id))
		fixtureExec(t, owner, `INSERT INTO portal_review_invitation_opt_outs(issuer,subject) VALUES($1,$2)`, retentionIssuer, subject(id))
	}
	kept := []string{"back", "day-before", "invited-again", "member", "operator", "past-staff", "suspended", "unknown"}
	for _, run := range []string{"first", "second"} {
		if _, err := PurgeExpiredClients(ctx, owner, time.Now()); err != nil {
			t.Fatal(run, err)
		}
		for _, table := range []string{"portal_review_invitation_queue", "portal_review_invitation_opt_outs"} {
			rows, err := owner.Query(ctx, "SELECT subject FROM public."+table)
			if err != nil {
				t.Fatal(err)
			}
			subjects, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, id := range everybody {
				if slices.Contains(subjects, subject(id)) {
					got = append(got, id)
				}
			}
			if !slices.Equal(got, kept) {
				t.Errorf("%s run: %s keeps %v, want %v", run, table, got, kept)
			}
		}
	}
}

// A colleague's project can be delivered long after the person who ordered it
// has left. Their objection may be gone by then, so having left is enough.
func TestReviewDispatchSkipsSomebodyWhoLeft(t *testing.T) {
	b, owner, subject, _, enable := reviewDispatchFixture(t)
	linkReviewDispatchDirectory(t, b, func(_ context.Context, id string) (customeridentity.Account, error) {
		return reviewDispatchAccount(id)
	})
	fixtureExec(t, owner, `DELETE FROM portal_memberships WHERE subject=$1`, subject)
	enable()
	send := func(context.Context, string, string, string, string) error {
		t.Error("somebody who left was sent a review invitation")
		return nil
	}
	if err := b.svc.SendQueuedReviewInvitations(t.Context(), reviewTestDestination, send); err != nil {
		t.Fatal(err)
	}
}

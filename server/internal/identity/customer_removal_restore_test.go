package identity

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
)

func TestRestoredCustomerRemovalCommitsOnlyAfterProviderVerification(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	target := fixtureDeletionTarget("fixture-restore-original")
	subject := customeridentity.DexSubject(target.UserID, customeridentity.ZitadelConnectorID)
	unrelated := customeridentity.DexSubject("fixture-restore-unrelated", customeridentity.ZitadelConnectorID)
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_memberships(issuer,subject,client_id,role)
 VALUES ($1,$2,'client-a','client'),($1,$2,'client-b','client'),($1,$3,'client-a','client')`, b.f.issuer, subject, unrelated); err != nil {
		t.Fatal(err)
	}
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_review_invitation_opt_outs(issuer,subject)
 VALUES ($1,$2),($1,$3)`, b.f.issuer, subject, unrelated); err != nil {
		t.Fatal(err)
	}
	b.invite(subject, "client-c", "client")
	provider := &fixtureAccountDeletion{current: target, journal: &fixtureDeletionJournal{target: target}, err: errors.New("fixture restore provider unavailable")}
	held := func() bool { return true }
	if err := b.svc.ReplayCustomerRemoval(t.Context(), b.f.issuer, target, provider, held); err == nil {
		t.Fatal("restored access was reported reconciled without a provider result")
	}
	if count := b.memberships(subject, "client"); count != 2 {
		t.Fatalf("provider failure committed part of the restored portal operation: %d", count)
	}
	provider.err = nil
	for range 2 {
		if err := b.svc.ReplayCustomerRemoval(t.Context(), b.f.issuer, target, provider, held); err != nil {
			t.Fatal(err)
		}
	}
	var complete bool
	if err := b.pool.QueryRow(t.Context(), `SELECT
 NOT EXISTS (SELECT 1 FROM portal_memberships WHERE issuer=$1 AND subject=$2)
 AND NOT EXISTS (SELECT 1 FROM portal_invitations WHERE issuer=$1 AND subject=$2 AND NOT revoked)
 AND EXISTS (SELECT 1 FROM portal_customer_deletions WHERE issuer=$1 AND subject=$2 AND confirmed_at IS NOT NULL)
 AND NOT EXISTS (SELECT 1 FROM portal_review_invitation_opt_outs WHERE issuer=$1 AND subject=$2)
 AND EXISTS (SELECT 1 FROM portal_review_invitation_opt_outs WHERE issuer=$1 AND subject=$3)`,
		b.f.issuer, subject, unrelated).Scan(&complete); err != nil || !complete || provider.effects != 1 || b.memberships(unrelated, "client") != 1 {
		t.Fatalf("restored access was not reconciled for the exact account: %t, %v", complete, err)
	}
}

func TestRestoredCustomerRemovalProtectsOperatorsAndConflictingRecords(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	target := fixtureDeletionTarget("fixture-restore-protected")
	subject := customeridentity.DexSubject(target.UserID, customeridentity.ZitadelConnectorID)
	ctx := t.Context()
	if _, err := b.pool.Exec(ctx, `INSERT INTO portal_memberships(issuer,subject,client_id,role)
 VALUES ($1,$2,'client-a','operator')`, b.f.issuer, subject); err != nil {
		t.Fatal(err)
	}
	provider := &fixtureAccountDeletion{current: target, journal: &fixtureDeletionJournal{target: target}}
	held := func() bool { return true }
	requireRefused := func(ctx context.Context, issuer string, hold func() bool) {
		t.Helper()
		if err := b.svc.ReplayCustomerRemoval(ctx, issuer, target, provider, hold); !errors.Is(err, ErrDenied) || provider.calls != 0 {
			t.Fatalf("protected restoration reached provider removal: %v", err)
		}
	}
	requireRefused(ctx, b.f.issuer, held)
	if _, err := b.pool.Exec(ctx, `DELETE FROM portal_memberships WHERE issuer=$1 AND subject=$2`, b.f.issuer, subject); err != nil {
		t.Fatal(err)
	}
	if _, err := b.pool.Exec(ctx, `INSERT INTO portal_customer_deletions(issuer,subject,provider_organization,provider_created_at)
 VALUES ($1,$2,$3,$4)`, b.f.issuer, subject, target.Organization, target.CreatedAt.Add(time.Nanosecond).Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	requireRefused(ctx, b.f.issuer, held)
	requireRefused(ctx, "https://other.example.test", held)
	requireRefused(ctx, b.f.issuer, func() bool { return false })
}

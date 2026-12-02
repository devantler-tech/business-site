package identity

import (
	"errors"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
)

func TestRestoredCustomerRemovalRunsWithoutReopeningTheIssuer(t *testing.T) {
	b := newBrowserFixture(t)
	ctx := t.Context()
	const issuer = "https://held.example.invalid/dex"
	target := fixtureDeletionTarget("restored-customer")
	subject := customeridentity.DexSubject(target.UserID, customeridentity.ZitadelConnectorID)
	protected := fixtureDeletionTarget("restored-operator")
	operator := customeridentity.DexSubject(protected.UserID, customeridentity.ZitadelConnectorID)
	if _, err := b.pool.Exec(ctx, `INSERT INTO portal_memberships(issuer,subject,client_id,role)
 VALUES ($1,$2,'client-a','client'),($1,$2,'client-b','client')`, issuer, subject); err != nil {
		t.Fatal(err)
	}
	provider := &fixtureAccountDeletion{current: target, journal: &fixtureDeletionJournal{target: target}}
	held := false
	replay, err := NewRestoredCustomerRemoval(b.pool, issuer, []string{operator}, provider, func() bool { return held })
	if err != nil {
		t.Fatalf("held recovery needed a serving issuer: %v", err)
	}
	if err := replay(ctx, issuer, target); !errors.Is(err, ErrDenied) || provider.calls != 0 {
		t.Fatalf("recovery reached the provider without an active hold: %v", err)
	}
	held = true
	if err := replay(ctx, "https://foreign.example.invalid/dex", target); !errors.Is(err, ErrDenied) || provider.calls != 0 {
		t.Fatalf("recovery reached the provider with a different issuer: %v", err)
	}
	if err := replay(ctx, issuer, target); err != nil || b.memberships(subject, "client") != 0 || provider.effects != 1 {
		t.Fatalf("the held recovery could not remove the exact customer: %v", err)
	}
	provider.current, provider.journal.target = protected, protected
	if err := replay(ctx, issuer, protected); !errors.Is(err, ErrDenied) || provider.calls != 1 {
		t.Fatalf("recovery reached the provider for a configured operator with no membership: %v", err)
	}
}

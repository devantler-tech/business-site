package journal

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/identity"
)

func TestReplayAuthenticatesAllEntriesBeforeApplyingConfirmedRemoval(t *testing.T) {
	for _, test := range []string{"confirmed", "unregistered", "empty", "pending beside confirmation", "wrong organization", "wrong issuer", "conflicting target"} {
		t.Run(test, func(t *testing.T) {
			ctx := t.Context()
			j := makeFixtureJournal(t, &bucketFixture{t: t, objects: map[string][]byte{}})
			if test != "unregistered" {
				if err := j.Register(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if test != "unregistered" && test != "empty" {
				recordFixtureConfirmation(t, j, customer)
			}
			if test == "pending beside confirmation" || test == "conflicting target" {
				other := customer
				if test == "pending beside confirmation" {
					other.UserID = "another-fixture-user"
				} else {
					other.CreatedAt = other.CreatedAt.Add(time.Nanosecond)
				}
				if err := j.RecordDeletionIntent(ctx, testIssuer, other); err != nil {
					t.Fatal(err)
				}
				if test == "conflicting target" {
					if err := j.RecordDeletionConfirmation(ctx, testIssuer, other); err != nil {
						t.Fatal(err)
					}
				}
			}
			issuer, organization := testIssuer, customer.Organization
			if test == "wrong organization" {
				organization = "other-organization"
			}
			if test == "wrong issuer" {
				issuer = "https://another.example.test"
			}
			applied := 0
			err := j.ReplayConfirmed(ctx, issuer, organization, func() bool { return true }, func(_ context.Context, issuer string, target identity.CustomerDeletionTarget) error {
				applied++
				if issuer != testIssuer || target != customer {
					t.Fatal("restoration changed the authenticated account")
				}
				return nil
			})
			if test == "confirmed" {
				if err != nil || applied != 1 {
					t.Fatalf("confirmed removal did not replay: %d, %v", applied, err)
				}
			} else if !errors.Is(err, ErrUnconfirmed) || applied != 0 {
				t.Fatalf("incomplete or conflicting evidence reached the restored systems: %d, %v", applied, err)
			}
		})
	}
}

func TestReplayRefusesInventoryChangedDuringRestore(t *testing.T) {
	ctx := t.Context()
	j := makeFixtureJournal(t, &bucketFixture{t: t, objects: map[string][]byte{}})
	if err := j.Register(ctx); err != nil {
		t.Fatal(err)
	}
	recordFixtureConfirmation(t, j, customer)
	later := customer
	later.UserID = "later-fixture-customer"
	err := j.ReplayConfirmed(ctx, testIssuer, customer.Organization, func() bool { return true }, func(context.Context, string, identity.CustomerDeletionTarget) error {
		return j.RecordDeletionIntent(ctx, testIssuer, later)
	})
	if !errors.Is(err, ErrUnconfirmed) {
		t.Fatalf("restore cleared while a new intent needed resolution: %v", err)
	}
}

func TestReplayRefusesWhenRestoreHoldIsLost(t *testing.T) {
	for _, trial := range []struct {
		name              string
		dropAfterListings int
		cancelAtCheck     bool
		wantListings      int
		wantEffects       int
	}{
		{name: "before replay"},
		{name: "during initial journal verification", dropAfterListings: 1, wantListings: 2},
		{name: "during final journal verification", dropAfterListings: 3, wantListings: 4, wantEffects: 1},
		{name: "canceled during final hold check", dropAfterListings: 5, cancelAtCheck: true, wantListings: 4, wantEffects: 1},
	} {
		t.Run(trial.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			bucket := &bucketFixture{t: t, objects: map[string][]byte{}}
			j := makeFixtureJournal(t, bucket)
			if err := j.Register(ctx); err != nil {
				t.Fatal(err)
			}
			recordFixtureConfirmation(t, j, customer)
			applied := 0
			held := func() bool {
				bucket.mu.Lock()
				defer bucket.mu.Unlock()
				if trial.cancelAtCheck && bucket.listReads == 4 {
					cancel()
				}
				return bucket.listReads < trial.dropAfterListings
			}
			err := j.ReplayConfirmed(ctx, testIssuer, customer.Organization, held, func(context.Context, string, identity.CustomerDeletionTarget) error {
				applied++
				return nil
			})
			if !errors.Is(err, ErrUnconfirmed) || applied != trial.wantEffects || bucket.listReads != trial.wantListings {
				t.Fatalf("restore hold lost: replayed %d, listed %d times, error %v", applied, bucket.listReads, err)
			}
		})
	}
}

func recordFixtureConfirmation(t *testing.T, j *Journal, target identity.CustomerDeletionTarget) {
	t.Helper()
	if err := j.RecordDeletionIntent(t.Context(), testIssuer, target); err != nil {
		t.Fatal(err)
	}
	if err := j.RecordDeletionConfirmation(t.Context(), testIssuer, target); err != nil {
		t.Fatal(err)
	}
}

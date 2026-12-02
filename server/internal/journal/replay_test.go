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
			err := j.ReplayConfirmed(ctx, issuer, organization, func(_ context.Context, issuer string, target identity.CustomerDeletionTarget) error {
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
	err := j.ReplayConfirmed(ctx, testIssuer, customer.Organization, func(context.Context, string, identity.CustomerDeletionTarget) error {
		return j.RecordDeletionIntent(ctx, testIssuer, later)
	})
	if !errors.Is(err, ErrUnconfirmed) {
		t.Fatalf("restore cleared while a new intent needed resolution: %v", err)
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

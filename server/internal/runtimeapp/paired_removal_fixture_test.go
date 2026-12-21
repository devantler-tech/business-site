package runtimeapp

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/identity"
)

func TestPairedRemovalFixtureBindsTheRunBeforeOpeningTheJournal(t *testing.T) {
	for _, trial := range []struct {
		name   string
		change func(*pairedRemovalFixtureProjection)
	}{
		{"production namespace", func(f *pairedRemovalFixtureProjection) {
			f.Journal.Namespace = "business-site"
			f.JournalScope = f.Journal.scope()
		}},
		{"different rehearsal", func(f *pairedRemovalFixtureProjection) {
			f.Journal.Namespace = "portal-recovery-457"
			f.JournalScope = f.Journal.scope()
		}},
		{"different journal bucket", func(f *pairedRemovalFixtureProjection) {
			f.Journal.Bucket = "other-fixture"
		}},
		{"invalid run", func(f *pairedRemovalFixtureProjection) {
			f.Run = "456.prod"
			f.Journal.Namespace = "portal-recovery-" + f.Run
			f.JournalScope = f.Journal.scope()
		}},
		{"same removed and control customer", func(f *pairedRemovalFixtureProjection) { f.ControlUserID = f.RemovedUserID }},
		{"invalid customer id", func(f *pairedRemovalFixtureProjection) { f.RemovedUserID = "unknown" }},
		{"missing control customer", func(f *pairedRemovalFixtureProjection) { f.ControlUserID = "" }},
		{"invalid organization", func(f *pairedRemovalFixtureProjection) { f.Organization = "customers" }},
		{"missing creation time", func(f *pairedRemovalFixtureProjection) { f.RemovedCreated = time.Time{} }},
	} {
		t.Run(trial.name, func(t *testing.T) {
			fixture := testPairedRemovalFixture()
			trial.change(&fixture)
			err := fixture.seed(t.Context(), func() (pairedRemovalFixtureJournal, error) {
				t.Fatal("invalid fixture opened the journal")
				return nil, nil
			})
			if !errors.Is(err, ErrConfig) {
				t.Fatalf("invalid fixture was not refused: %v", err)
			}
		})
	}
}

func TestPairedRemovalFixtureRecordsOnlyTheRemovedCustomerInOrder(t *testing.T) {
	for _, trial := range []struct {
		name, failOn string
		want         []string
	}{
		{"confirmed fixture", "", []string{"register", "intent", "confirmation"}},
		{"unavailable registration", "register", []string{"register"}},
		{"unavailable intent", "intent", []string{"register", "intent"}},
		{"unavailable confirmation", "confirmation", []string{"register", "intent", "confirmation"}},
	} {
		t.Run(trial.name, func(t *testing.T) {
			fixture := testPairedRemovalFixture()
			journal := &testPairedRemovalFixtureJournal{t: t, failOn: trial.failOn, fixture: fixture}
			err := fixture.seed(t.Context(), func() (pairedRemovalFixtureJournal, error) { return journal, nil })
			if (err != nil) != (trial.failOn != "") || (err != nil && !errors.Is(err, ErrConfig)) ||
				!slices.Equal(journal.calls, trial.want) {
				t.Fatalf("fixture seeding returned %v after %v, want %v", err, journal.calls, trial.want)
			}
		})
	}
}

func testPairedRemovalFixture() pairedRemovalFixtureProjection {
	fixture := pairedRemovalFixtureProjection{
		Run: "456", Organization: "123", RemovedUserID: "800", ControlUserID: "900",
		RemovedCreated: time.Date(2026, 12, 4, 17, 0, 0, 0, time.FixedZone("CET", 3600)),
		Journal: restoredRemovalJournalProjection{
			customerRemovalJournalProjection: customerRemovalJournalProjection{
				Account: "0123456789abcdef0123456789abcdef", Bucket: "journal-fixture", Namespace: "portal-recovery-456",
			},
		},
	}
	fixture.JournalScope = fixture.Journal.scope()
	return fixture
}

type testPairedRemovalFixtureJournal struct {
	t       *testing.T
	failOn  string
	fixture pairedRemovalFixtureProjection
	calls   []string
}

func (j *testPairedRemovalFixtureJournal) Register(context.Context) error {
	return j.record("register")
}

func (j *testPairedRemovalFixtureJournal) RecordDeletionIntent(_ context.Context, issuer string, target identity.CustomerDeletionTarget) error {
	j.checkTarget(issuer, target)
	return j.record("intent")
}

func (j *testPairedRemovalFixtureJournal) RecordDeletionConfirmation(_ context.Context, issuer string, target identity.CustomerDeletionTarget) error {
	j.checkTarget(issuer, target)
	return j.record("confirmation")
}

func (j *testPairedRemovalFixtureJournal) checkTarget(issuer string, target identity.CustomerDeletionTarget) {
	j.t.Helper()
	want := identity.CustomerDeletionTarget{
		UserID: j.fixture.RemovedUserID, Organization: j.fixture.Organization, CreatedAt: j.fixture.RemovedCreated.UTC(),
	}
	if issuer != "https://dex-restore.portal-recovery-456.svc.cluster.local" || target != want {
		j.t.Fatal("fixture changed the issuer or recorded a different customer")
	}
}

func (j *testPairedRemovalFixtureJournal) record(step string) error {
	j.calls = append(j.calls, step)
	if j.failOn == step {
		return errors.New("fictional storage failed")
	}
	return nil
}

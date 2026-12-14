package runtimeapp

import (
	"context"
	"regexp"
	"time"

	"github.com/devantler-tech/business-site/server/internal/identity"
)

var pairedRemovalFixtureID = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)

type pairedRemovalFixtureProjection struct {
	Run            string                           `json:"run"`
	Journal        restoredRemovalJournalProjection `json:"journal"`
	JournalScope   string                           `json:"journalScopeSha256"`
	Organization   string                           `json:"organization"`
	RemovedUserID  string                           `json:"removedUserId"`
	ControlUserID  string                           `json:"controlUserId"`
	RemovedCreated time.Time                        `json:"removedCreatedAt"`
}

type pairedRemovalFixtureJournal interface {
	identity.CustomerAccountDeletionJournal
	Register(context.Context) error
}

// SeedPairedRemovalFixture records fictional removal evidence for one recovery
// run. The matching restore job only reads this independent journal.
func SeedPairedRemovalFixture(ctx context.Context, filename string) error {
	var fixture pairedRemovalFixtureProjection
	if !readPrivateJSONProjection(filename, &fixture) {
		return ErrConfig
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return fixture.seed(ctx, func() (pairedRemovalFixtureJournal, error) {
		return fixture.Journal.open(fixture.JournalScope, "portal-recovery-"+fixture.Run)
	})
}

func (fixture pairedRemovalFixtureProjection) seed(ctx context.Context, open func() (pairedRemovalFixtureJournal, error)) error {
	namespace := "portal-recovery-" + fixture.Run
	if ctx.Err() != nil || fixture.Journal.Namespace != namespace || fixture.Journal.scope() != fixture.JournalScope ||
		!pairedRemovalFixtureID.MatchString(fixture.Run) || !pairedRemovalFixtureID.MatchString(fixture.Organization) ||
		!pairedRemovalFixtureID.MatchString(fixture.RemovedUserID) || !pairedRemovalFixtureID.MatchString(fixture.ControlUserID) ||
		fixture.RemovedUserID == fixture.ControlUserID || fixture.RemovedCreated.IsZero() {
		return ErrConfig
	}
	store, err := open()
	if err != nil {
		return ErrConfig
	}
	issuer := "https://dex-restore." + namespace + ".svc.cluster.local"
	target := identity.CustomerDeletionTarget{
		UserID: fixture.RemovedUserID, Organization: fixture.Organization, CreatedAt: fixture.RemovedCreated.UTC(),
	}
	if store.Register(ctx) != nil || store.RecordDeletionIntent(ctx, issuer, target) != nil ||
		store.RecordDeletionConfirmation(ctx, issuer, target) != nil {
		return ErrConfig
	}
	return nil
}

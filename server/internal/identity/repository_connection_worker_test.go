package identity

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/customerapp"
	"github.com/devantler-tech/business-site/server/internal/repository"
)

// The daily check does nothing with an App that does not fit, so the real one must.
var _ repositoryCheckApp = (*customerapp.App)(nil)

type repositoryCheckFixture struct {
	*fakeRepositories
	verifyErr error
	checked   []int64
	lookup    func(repository.Connection) (bool, error)
}

func (f *repositoryCheckFixture) VerifyIdentity(_ context.Context, id int64) error {
	if id != f.AppID() {
		return repository.StepSetup
	}
	return f.verifyErr
}

func (f *repositoryCheckFixture) ConnectionActive(_ context.Context, appID int64, connection repository.Connection) (bool, error) {
	if appID != f.AppID() {
		return false, repository.StepSetup
	}
	f.checked = append(f.checked, connection.ID)
	return f.lookup(connection)
}

func TestDailyRepositoryCheck(t *testing.T) {
	for _, name := range []string{"complete", "incomplete", "wrong key", "reconnected", "paused in portal"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			b, ada := connectedMember(t)
			owner := migrationDB(t)
			fixtureExec(t, owner, "DELETE FROM portal_repository_check_days")
			setFixturePortalFlags(t, b, repositoryFlags, []any{true, true})
			retained := exampleRepository
			retained.RepositoryID++
			otherApp := exampleRepository
			otherApp.AppID++
			otherApp.RepositoryID += 2
			for _, row := range []customerRepository{retained, otherApp} {
				if err := b.svc.connectRepository(ctx, ada, "client-ada", row); err != nil {
					t.Fatal(err)
				}
			}

			fake := &repositoryCheckFixture{fakeRepositories: &fakeRepositories{}}
			replica := New(b.svc.pool, b.svc.broker, b.svc.flags)
			second := &repositoryCheckFixture{fakeRepositories: &fakeRepositories{}}
			second.lookup = func(repository.Connection) (bool, error) {
				t.Error("second replica checked GitHub")
				return true, nil
			}
			if err := replica.LinkCustomerRepositories(second); err != nil {
				t.Fatal(err)
			}
			fake.lookup = func(row repository.Connection) (bool, error) {
				if name == "complete" {
					if err := replica.checkRepositoryConnections(ctx); err != nil {
						t.Fatal(err)
					}
				}
				if row.ID == retained.RepositoryID {
					if name == "incomplete" {
						return false, repository.StepToken
					}
					return true, nil
				}
				if name == "reconnected" {
					if err := b.svc.connectRepository(ctx, ada, "client-ada", exampleRepository); err != nil {
						t.Fatal(err)
					}
				}
				if name == "paused in portal" {
					setFixturePortalFlags(t, b, repositoryFlags, []any{true, false})
				}
				return false, nil
			}
			if name == "wrong key" {
				fake.verifyErr = repository.StepSetup
			}

			// A foundation without the App has no work and records no attempt.
			if err := b.svc.checkRepositoryConnections(ctx); err != nil || fixtureCount(t, "portal_repository_check_days") != 0 {
				t.Fatalf("check without an App: %v", err)
			}
			if err := b.svc.LinkCustomerRepositories(fake); err != nil {
				t.Fatal(err)
			}
			err := b.svc.checkRepositoryConnections(ctx)
			switch name {
			case "incomplete":
				if !errors.Is(err, repository.StepToken) {
					t.Fatalf("check with incomplete GitHub response: %v", err)
				}
			case "wrong key":
				if !errors.Is(err, repository.StepSetup) {
					t.Fatalf("check with unexpected App identity: %v", err)
				}
			default:
				if err != nil {
					t.Fatal(err)
				}
			}
			want := []customerRepository{exampleRepository, retained, otherApp}
			switch name {
			case "complete":
				want = want[1:]
			case "reconnected":
				want = []customerRepository{retained, otherApp, exampleRepository}
			}
			connected(t, b, ada, "client-ada", want...)

			// A check later on the same UTC day makes no GitHub calls either.
			setFixturePortalFlags(t, b, repositoryFlags, []any{true, true})
			if err := replica.checkRepositoryConnections(ctx); err != nil || len(second.checked) != 0 || fixtureCount(t, "portal_repository_check_days") != 1 {
				t.Fatalf("second check today: %v", err)
			}
			wantChecked := []int64{exampleRepository.RepositoryID, retained.RepositoryID}
			switch name {
			case "wrong key":
				wantChecked = nil
			case "paused in portal":
				wantChecked = wantChecked[:1]
			}
			if !slices.Equal(fake.checked, wantChecked) {
				t.Errorf("checked IDs %v, want %v", fake.checked, wantChecked)
			}
		})
	}
}

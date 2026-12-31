package identity

import (
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/repository"
)

const (
	firstMessage  = "09361a39-7c1b-4371-907a-56c09b00e17b"
	secondMessage = "40237383-b327-4046-bb91-f9c112729673"
)

var exampleRepository = customerRepository{AppID: 5, InstallationID: 17, OwnerID: 42, RepositoryID: 31}

func repositoryMembers(t *testing.T) (b *browserFixture, ada, bo Principal) {
	t.Helper()
	b = newBrowserFixture(t)
	fixtureExec(t, migrationDB(t), `DELETE FROM portal_repository_messages`)
	return b, joinWorkspace(t, b, "ada", "client-ada", "client"), joinWorkspace(t, b, "bo", "client-bo", "client")
}

// joinWorkspace signs somebody in for the first time, with an invitation.
func joinWorkspace(t *testing.T, b *browserFixture, subject, workspace, role string) Principal {
	t.Helper()
	b.invite(subject, workspace, role)
	return authenticateExistingMember(t, b, subject)
}

// connectedMember is a member whose workspace has the example repository.
func connectedMember(t *testing.T) (*browserFixture, Principal) {
	t.Helper()
	b, ada, _ := repositoryMembers(t)
	if err := b.svc.connectRepository(t.Context(), ada, "client-ada", exampleRepository); err != nil {
		t.Fatal(err)
	}
	return b, ada
}

func connected(t *testing.T, b *browserFixture, p Principal, workspace string, want ...customerRepository) {
	t.Helper()
	found, err := b.svc.connectedRepositories(t.Context(), p, workspace)
	if err != nil || !slices.Equal(found, want) {
		t.Errorf("%s has %v, want %v: %v", workspace, found, want, err)
	}
}

func TestARepositoryBelongsToOneWorkspace(t *testing.T) {
	b, ada, bo := repositoryMembers(t)
	results := make([]error, 2)
	var both sync.WaitGroup
	both.Go(func() { results[0] = b.svc.connectRepository(t.Context(), ada, "client-ada", exampleRepository) })
	both.Go(func() { results[1] = b.svc.connectRepository(t.Context(), bo, "client-bo", exampleRepository) })
	both.Wait()
	if results[0] != nil {
		// The other customer was first, so tell the rest of the test who won.
		results[0], results[1], ada, bo = results[1], results[0], bo, ada
	}
	if results[0] != nil || !errors.Is(results[1], errRepositoryTaken) || fixtureCount(t, "portal_repository_connections") != 1 {
		t.Fatalf("two customers at the same moment ended with %v", results)
	}
}

func TestReconnectingKeepsOneConnection(t *testing.T) {
	b, ada, bo := repositoryMembers(t)
	again := exampleRepository
	again.InstallationID = 18
	for _, chosen := range []customerRepository{exampleRepository, exampleRepository, again} {
		if err := b.svc.connectRepository(t.Context(), ada, "client-ada", chosen); err != nil {
			t.Fatal(err)
		}
		connected(t, b, ada, "client-ada", chosen)
	}
	if err := b.svc.connectRepository(t.Context(), bo, "client-bo", exampleRepository); !errors.Is(err, errRepositoryTaken) {
		t.Errorf("another workspace took the repository: %v", err)
	}
	connected(t, b, ada, "client-ada", again)

	// Bo can't end what belongs to Ada, and Ada can.
	if err := b.svc.disconnectRepository(t.Context(), bo, "client-bo", exampleRepository.RepositoryID); err != nil {
		t.Error(err)
	}
	connected(t, b, ada, "client-ada", again)
	for range 2 {
		if err := b.svc.disconnectRepository(t.Context(), ada, "client-ada", exampleRepository.RepositoryID); err != nil {
			t.Error(err)
		}
		connected(t, b, ada, "client-ada")
	}
	if err := b.svc.connectRepository(t.Context(), bo, "client-bo", exampleRepository); err != nil {
		t.Errorf("a repository that is free again can't be connected: %v", err)
	}
}

func TestOnlyACurrentMemberConnectsARepository(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, b *browserFixture, p *Principal) string{
		"another workspace": func(*testing.T, *browserFixture, *Principal) string { return "client-bo" },
		"revoked": func(t *testing.T, b *browserFixture, _ *Principal) string {
			fixtureExec(t, b.pool, `UPDATE portal_memberships SET revoked=true WHERE client_id='client-ada'`)
			return "client-ada"
		},
		"an operator": func(t *testing.T, b *browserFixture, p *Principal) string {
			*p = joinWorkspace(t, b, "operator", "client-ada", "operator")
			return "client-ada"
		},
		"an older membership": func(_ *testing.T, _ *browserFixture, p *Principal) string {
			p.membershipIncarnation = firstMessage
			return "client-ada"
		},
		"a closed workspace": func(t *testing.T, _ *browserFixture, _ *Principal) string {
			fixtureExec(t, migrationDB(t), `INSERT INTO portal_workspace_settings(workspace_id,display_name,closed_at) VALUES('client-ada','Ada',now())
 ON CONFLICT (workspace_id) DO UPDATE SET closed_at=now()`)
			return "client-ada"
		},
		"an agent that only looks": func(_ *testing.T, _ *browserFixture, p *Principal) string {
			p.viewer = &agentViewer{}
			return "client-ada"
		},
	} {
		t.Run(name, func(t *testing.T) {
			b, ada := connectedMember(t)
			workspace := change(t, b, &ada)
			other := exampleRepository
			other.RepositoryID = 32
			if err := b.svc.connectRepository(t.Context(), ada, workspace, other); !errors.Is(err, ErrDenied) {
				t.Errorf("connecting gave %v", err)
			}
			if err := b.svc.disconnectRepository(t.Context(), ada, workspace, exampleRepository.RepositoryID); !errors.Is(err, ErrDenied) {
				t.Errorf("disconnecting gave %v", err)
			}
			if ada.viewer == nil {
				connected(t, b, ada, workspace)
			}
			if fixtureCount(t, "portal_repository_connections") != 1 {
				t.Error("a refused person changed the connections")
			}
		})
	}
}

func TestAMessageOnlyEndsAccess(t *testing.T) {
	sibling := customerRepository{AppID: 5, InstallationID: 17, OwnerID: 42, RepositoryID: 32}
	elsewhere := customerRepository{AppID: 5, InstallationID: 18, OwnerID: 43, RepositoryID: 33}
	for name, tc := range map[string]struct {
		message repository.InstallationWebhook
		left    []customerRepository
	}{
		"installation ended":           {repository.InstallationWebhook{RevokedInstallationID: 17}, []customerRepository{elsewhere}},
		"repository removed":           {repository.InstallationWebhook{RevokedRepositories: []repository.Access{{InstallationID: 17, RepositoryID: 31}}}, []customerRepository{sibling, elsewhere}},
		"removed somewhere else":       {repository.InstallationWebhook{RevokedRepositories: []repository.Access{{InstallationID: 18, RepositoryID: 31}}}, []customerRepository{exampleRepository, sibling, elsewhere}},
		"repository deleted":           {repository.InstallationWebhook{RevokedRepositories: []repository.Access{{RepositoryID: 31}, {RepositoryID: 33}}}, []customerRepository{sibling}},
		"transferred by its owner":     {repository.InstallationWebhook{RevokedRepositories: []repository.Access{{RepositoryID: 31, PreviousOwnerID: 42}}}, []customerRepository{sibling, elsewhere}},
		"transferred by somebody else": {repository.InstallationWebhook{RevokedRepositories: []repository.Access{{RepositoryID: 31, PreviousOwnerID: 43}}}, []customerRepository{exampleRepository, sibling, elsewhere}},
		"resumed":                      {repository.InstallationWebhook{RecheckInstallationID: 19}, []customerRepository{exampleRepository, sibling, elsewhere}},
	} {
		t.Run(name, func(t *testing.T) {
			b, ada, _ := repositoryMembers(t)
			for _, chosen := range []customerRepository{exampleRepository, sibling, elsewhere} {
				if err := b.svc.connectRepository(t.Context(), ada, "client-ada", chosen); err != nil {
					t.Fatal(err)
				}
			}
			tc.message.DeliveryID = firstMessage
			if err := b.svc.endRepositoryAccess(t.Context(), tc.message); err != nil {
				t.Fatal(err)
			}
			connected(t, b, ada, "client-ada", tc.left...)
		})
	}
}

func TestARepeatedMessageChangesNothing(t *testing.T) {
	b, ada, _ := repositoryMembers(t)
	ended := repository.InstallationWebhook{DeliveryID: firstMessage, RevokedInstallationID: 17}
	if err := b.svc.endRepositoryAccess(t.Context(), ended); err != nil {
		t.Fatal(err)
	}
	if err := b.svc.connectRepository(t.Context(), ada, "client-ada", exampleRepository); err != nil {
		t.Fatal(err)
	}
	if err := b.svc.endRepositoryAccess(t.Context(), ended); err != nil {
		t.Fatal(err)
	}
	connected(t, b, ada, "client-ada", exampleRepository)

	// A message that failed halfway isn't counted as handled. After 30 days its number goes.
	fixtureExec(t, migrationDB(t), `UPDATE portal_repository_messages SET handled_at=now()-interval '31 days'`)
	broken := repository.InstallationWebhook{DeliveryID: "not a number", RevokedInstallationID: 17}
	if err := b.svc.endRepositoryAccess(t.Context(), broken); !errors.Is(err, errRepositoryStorage) || fixtureCount(t, "portal_repository_messages") != 1 {
		t.Errorf("a message without a number gave %v", err)
	}
	ended.DeliveryID = secondMessage
	if err := b.svc.endRepositoryAccess(t.Context(), ended); err != nil || fixtureCount(t, "portal_repository_messages") != 1 {
		t.Errorf("the old number stayed: %v", err)
	}
	connected(t, b, ada, "client-ada")
}

func TestAConnectionGoesWithTheWorkspace(t *testing.T) {
	connectedMember(t)
	fixtureExec(t, migrationDB(t), `DELETE FROM portal_workspaces WHERE id='client-ada'`)
	if fixtureCount(t, "portal_repository_connections") != 0 {
		t.Error("the connection stayed after the workspace was deleted")
	}
}

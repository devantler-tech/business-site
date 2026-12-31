package journal

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/identity"
)

func TestReplayConfirmedProjectRemovals(t *testing.T) {
	ctx := t.Context()
	store := &bucketFixture{t: t, objects: map[string][]byte{}}
	j := makeFixtureJournal(t, store)
	removal := identity.ProjectRemoval{Request: "fictional-project", Workspace: "Fictional studio", CreatedAt: customer.CreatedAt, Issuer: testIssuer,
		Subject: "fictional-operator", Incarnation: "00000000-0000-0000-0000-000000000001"}
	if j.RecordProjectIntent(ctx, removal) == nil {
		t.Fatal("unregistered journal admitted a project")
	}
	if err := j.Register(ctx); err != nil {
		t.Fatal(err)
	}
	if j.RecordProjectConfirmation(ctx, removal) == nil {
		t.Fatal("confirmation without intent")
	}
	recordFixtureConfirmation(t, j, customer)
	if err := j.RecordProjectIntent(ctx, removal); err != nil {
		t.Fatal(err)
	}
	var accounts, projects int
	account := func(_ context.Context, issuer string, target identity.CustomerDeletionTarget) error {
		if issuer != testIssuer || target != customer {
			t.Fatal("project evidence reached sign-in storage")
		}
		accounts++
		return nil
	}
	project := func(_ context.Context, entry identity.ProjectRemoval) error {
		if entry != removal {
			t.Fatal("authenticated project, workspace or operator changed")
		}
		projects++
		return nil
	}
	held := func() bool { return true }
	replay := func() error { return j.ReplayRemovals(ctx, testIssuer, customer.Organization, held, account, project) }
	if !errors.Is(replay(), ErrUnconfirmed) || accounts+projects != 0 {
		t.Fatal("unconfirmed deletion released replay")
	}
	different := removal
	different.Workspace = "other-workspace"
	if j.RecordProjectConfirmation(ctx, different) == nil {
		t.Fatal("confirmation changed workspace")
	}
	for range 2 {
		if err := j.RecordProjectConfirmation(ctx, removal); err != nil {
			t.Fatal(err)
		}
	}
	if j.ReplayConfirmed(ctx, testIssuer, customer.Organization, held, account) == nil || accounts != 0 {
		t.Fatal("account-only replay silently skipped project")
	}
	if err := replay(); err != nil || accounts != 1 || projects != 1 {
		t.Fatal("paired removals", accounts, projects, err)
	}
	for key, data := range store.objects {
		if strings.Contains(key, removal.Request) || bytes.Contains(data, []byte(removal.Subject)) {
			t.Fatal("exposed deletion record")
		}
	}
	key, _, err := j.projectBinding(removal)
	if err != nil {
		t.Fatal(err)
	}
	store.objects["/"+testBucket+"/"+key+confirmed][0] ^= 1
	if !errors.Is(replay(), ErrUnconfirmed) || accounts+projects != 2 {
		t.Fatal("changed evidence reached restored services")
	}
}

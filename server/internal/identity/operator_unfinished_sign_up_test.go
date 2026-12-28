package identity

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
)

func TestAnUnfinishedSignUpIsListedWithItsEmptyWorkspace(t *testing.T) {
	b := signUpFixture(t, noAccounts)
	directory := b.svc.customers.(*signUpDirectory)
	confirmSignUp(t, b, signUpConfirmation(t, b), "ready")
	id := directory.accounts[signUpAddress]
	if err := b.svc.LinkCustomerDirectory(&accountListDirectory{list: func(uint64) ([]customeridentity.Account, bool, error) {
		return []customeridentity.Account{{ID: id, Profile: customeridentity.Profile{Name: "Ada Example", Email: signUpAddress}}}, false, nil
	}, auditNameDirectory: auditNameDirectory{search: func(context.Context, string, uint64) ([]customeridentity.Account, bool, error) {
		return nil, false, nil
	}}}); err != nil {
		t.Fatal(err)
	}
	configureOperatorBrowser(t, b)
	const link = "Close the empty workspace"
	list := func() (string, []string) {
		t.Helper()
		page := mustPage(t, b, customerAccountsPath+"?lang=en")
		return page, accountsToDelete(t, page)
	}
	if page, got := list(); len(got) != 0 || strings.Contains(page, link) {
		t.Fatalf("an account that can still be finished is listed: %q", got)
	}

	owner := migrationDB(t)
	fixtureExec(t, owner, "UPDATE portal_invitations SET expires_at=now()-interval '1 minute' WHERE subject=$1", signUpSubject(id))
	var workspace string
	if err := owner.QueryRow(t.Context(), "SELECT workspace_id FROM portal_workspace_settings WHERE signed_up_at IS NOT NULL").Scan(&workspace); err != nil {
		t.Fatal(err)
	}
	unfinished := func(got []string) bool {
		return len(got) == 1 && strings.HasPrefix(got[0], "Ada Example: Signed up, but never finished Last day ")
	}
	page, got := list()
	if !unfinished(got) || !strings.Contains(page, "workspace="+workspace+"&amp;view=close\">"+link) {
		t.Errorf("the unfinished account or its workspace is missing: %q", got)
	}
	if danish := accountsToDelete(t, mustPage(t, b, customerAccountsPath+"?lang=da")); !slices.ContainsFunc(danish, func(row string) bool {
		return strings.Contains(row, "Bad selv om kontoen, men blev aldrig færdig")
	}) {
		t.Errorf("Danish list: %q", danish)
	}

	fixtureExec(t, owner, "UPDATE portal_workspace_settings SET closed_at=now() WHERE workspace_id=$1", workspace)
	if page, got = list(); !unfinished(got) || strings.Contains(page, link) {
		t.Errorf("after the workspace is closed only the account is left: %q", got)
	}

	// A workspace that holds a project or was opened to somebody else is not an empty one.
	fixtureExec(t, owner, "UPDATE portal_workspace_settings SET closed_at=NULL WHERE workspace_id=$1", workspace)
	inUse := func(what, change, undo string) {
		t.Helper()
		fixtureExec(t, owner, change, workspace)
		if page, got := list(); len(got) != 1 || unfinished(got) || strings.Contains(page, link) {
			t.Errorf("%s: the workspace is offered for closing: %q", what, got)
		}
		fixtureExec(t, owner, undo, workspace)
	}
	inUse("a project", "INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief,started_by_operator) VALUES('"+proposalRequestID+"',$1,'"+secret()+"','website','A project','Started for the customer',true)",
		"DELETE FROM portal_requests WHERE client_id=$1")
	inUse("another invited person", "INSERT INTO portal_invitations(token_digest,issuer,subject,client_id,role,expires_at) SELECT sha256('another'),issuer,'another',client_id,role,expires_at FROM portal_invitations WHERE client_id=$1",
		"DELETE FROM portal_invitations WHERE client_id=$1 AND subject='another'")

	// A customer who signed in once is a member, with or without a request.
	fixtureExec(t, owner, "INSERT INTO portal_memberships(issuer,subject,client_id,role) SELECT issuer,subject,client_id,role FROM portal_invitations WHERE subject=$1", signUpSubject(id))
	if page, got = list(); len(got) != 0 || strings.Contains(page, link) {
		t.Errorf("a customer who finished is listed: %q", got)
	}
}

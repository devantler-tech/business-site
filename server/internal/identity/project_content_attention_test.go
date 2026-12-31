package identity

// cspell:words projekter gemt stoppede

import (
	"strings"
	"testing"
)

func TestOperatorIsAskedWhatAStoppedProjectStored(t *testing.T) {
	b, _ := stoppedCollection(t)
	owner := migrationDB(t)
	triageSignIn(t, b, "content-operator", "operator-workspace", "operator")
	flags := func(on bool) {
		setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress", "portal-project-code",
			"portal-project-handover", "portal-project-snapshot", "portal-project-content-inventory"),
			[]any{true, true, true, true, true, true, true, true, true, true, true, on})
	}
	listed := func(want bool, when string) {
		t.Helper()
		if strings.Contains(operatorInbox(t, b, "en"), `id="content-attention"`) != want {
			t.Fatalf("%s: listed=%t, want %t", when, !want, want)
		}
	}
	flags(true)
	fixtureExec(t, owner, endProject+"; "+strings.Replace(endHosting, "'1 month'", "'3 months'", 1))
	listed(false, "a project without hosting")
	fixtureExec(t, owner, `INSERT INTO portal_hosting_entitlements(request_id,client_id)
	 SELECT id,client_id FROM portal_requests WHERE id=$1`, proposalRequestID)
	listed(true, "a stopped project without an answer")
	for _, lang := range []string{"en", "da"} {
		expectText(t, operatorInbox(t, b, lang), progressOperatorPath+"?lang="+lang+"#project-content-inventory")
		expectText(t, mustPage(t, b, progressOperatorPath+"?lang="+lang), `id="project-content-inventory"`)
	}
	expectText(t, operatorInbox(t, b, "da"), "Stoppede projekter, der kan have gemt data")
	expectText(t, mustPage(t, b, "/portal/operator?lang=en"), "Check records")
	flags(false)
	listed(false, "the setting is off")
	flags(true)

	fixtureExec(t, owner, `UPDATE portal_request_closures SET closed_at=closed_at-interval '60 days'`)
	listed(true, "a project that stopped two months ago")

	form := workNativeForm(t, mustPage(t, b, progressOperatorPath+"?lang=en"), "content-inventory")
	form.Set("content", "none")
	if status, _, _ := b.request("POST", inventoryPath, form, b.site.URL); status != 303 {
		t.Fatalf("the answer returned %d", status)
	}
	listed(false, "answered")
}

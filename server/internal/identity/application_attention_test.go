package identity

import (
	"strings"
	"testing"
)

// cspell:words applikationer

func TestInternalOrderRegistrationTellsTheOperatorWhatToCorrect(t *testing.T) {
	b := registrationFixture(t)
	grantCompanyWorkspaceFixture(t)
	allowOrderConfirmation(t, b)
	const mistakes, unlisted = `id="application-mistakes-title"`, `id="unlisted-applications-title"`
	quiet := func(why string) {
		t.Helper()
		if page := operatorInbox(t, b, "en"); strings.Contains(page, mistakes) || strings.Contains(page, unlisted) {
			t.Errorf("%s, and the operator is told to correct something", why)
		}
	}
	quiet("nothing was read yet")
	registerFromFile(t, b, khoistApplicationFile, 1)
	id := registered(t, b).Request
	if id == "" {
		t.Fatal("the application is not registered")
	}
	quiet("the application is registered")

	// A broken file can't tell which application is gone.
	registerFromFile(t, b, strings.Replace(khoistApplicationFile, "pace-slow", "PRIVATE", 1), 1)
	mustTellOperator(t, b, map[string]string{
		"en": `devantler-tech/khoist: <span lang="en">line 3: pace is not one that the portal sells</span>`,
		"da": "Vores egne applikationer, der ikke kan registreres",
	})
	if page := operatorInbox(t, b, "en"); strings.Contains(page, unlisted) || strings.Contains(page, "PRIVATE") {
		t.Error("a broken file is taken for an empty one, or repeated")
	}

	registerFromFile(t, b, "applications: []\n", 1)
	link := `<a href="/portal/operator/requests/` + id + `?lang=`
	mustTellOperator(t, b, map[string]string{"en": link + `en">KHoist documentation</a>`, "da": link + `da">KHoist documentation</a>`})
	if state := registered(t, b); state.Closed || state.Order == "" {
		t.Fatalf("a removed entry ended its order: %+v", state)
	}
	registrationFlags(t, b, false)
	quiet("the registration is off")
	registrationFlags(t, b, true)
	owner := migrationDB(t)
	fixtureExec(t, owner, archiveListedProject, id)
	quiet("the operator archived the application")
	if strings.Contains(mustPage(t, b, overviewPath+"en"), "Check the list of company applications.") {
		t.Error("archived application still needs review on Overview")
	}
	fixtureExec(t, owner, "DELETE FROM portal_project_archives")

	// The operator ends the order, and that settles it.
	operator, _, err := b.svc.internalRegistrationActors(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	fixtureExec(t, b.pool, `INSERT INTO portal_order_ends(order_id,last_month,source,operator_issuer,operator_subject)
 VALUES($1,date_trunc('month',now())::date,'operator',$2,$3)`, registered(t, b).Order, operator.issuer, operator.subject)
	quiet("the order has ended")
}

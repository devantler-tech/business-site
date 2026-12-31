package identity

// cspell:words genåbn

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
)

const lastHostingMonth = `INSERT INTO portal_order_ends(order_id,last_month,source)
 SELECT id,date_trunc('month',now() AT TIME ZONE 'Europe/Copenhagen')::date,'stripe' FROM portal_orders`

func TestRetentionCustomerWorkspaceKeepsPaidAccessAfterClosing(t *testing.T) {
	b, _ := projectCodeFixture(t, true)
	customer := b.client
	operator := triageSignIn(t, b, "archive-operator", "operator-workspace", "operator")
	const detail = customerWorkspacePath + "?workspace=private-client-key&lang="
	const closePath = customerWorkspacePath + "/archive?lang=en"
	owner := migrationDB(t)
	refused := func(reason string) {
		t.Helper()
		page := mustPage(t, b, detail+"en")
		if !strings.Contains(page, reason) || !strings.Contains(page, "/operator/requests/"+proposalRequestID) ||
			strings.Contains(page, closePath) {
			t.Fatalf("the page did not explain %q and link to that project", reason)
		}
		form := url.Values{"workspace": {"private-client-key"}, "csrf_token": {b.csrf("/portal/")}}
		if status, _ := managementNativeRequest(b, closePath, form); status != http.StatusBadRequest {
			t.Fatalf("closed despite %q: %d", reason, status)
		}
	}
	refused("Choose the last month")
	fixtureExec(t, owner, lastHostingMonth)
	page := mustPage(t, b, detail+"en")
	if !strings.Contains(page, "No email is sent") || !strings.Contains(page, "keeps access") || strings.Contains(page, "End all access") {
		t.Fatal("the last month should allow closing without taking away access")
	}
	form := workNativeForm(t, page, "archive[?]lang=en")
	// The page was open when a new unpaid charge arrived.
	fixtureExec(t, owner, `INSERT INTO portal_order_charges(order_id,period,identity,gross_minor,net_minor,vat_minor)
 SELECT id,'acceptance','portal-'||id||'-acceptance',100,80,20 FROM portal_orders`)
	refused("A payment is still open")
	fixtureExec(t, owner, `UPDATE portal_order_charges SET state='settled',provider_ref='fictional',settled_at=now()`)
	if status, h := managementNativeRequest(b, closePath, form); status != http.StatusSeeOther ||
		h.Get("Location") != customerWorkspacePath+"?lang=en&view=closed" {
		t.Fatalf("closing did not return to Closed: %d", status)
	}
	end := url.Values{"workspace": {"private-client-key"}, "confirm": {"private-client-key"}, "csrf_token": form["csrf_token"]}
	if status, _, _ := b.request(http.MethodPost, operatorAPIRoot+"/workspaces/delete", end, b.site.URL); status != http.StatusConflict {
		t.Fatalf("ending access during the last month returned %d", status)
	}
	var intact bool
	if err := owner.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM portal_order_ends
 WHERE last_month=date_trunc('month',now() AT TIME ZONE 'Europe/Copenhagen')::date) AND
 EXISTS (SELECT 1 FROM portal_order_charges WHERE state='settled') AND
 NOT EXISTS (SELECT 1 FROM portal_customer_account_closures)`).Scan(&intact); err != nil || !intact {
		t.Fatalf("closing changed access, payment or hosting: %v", err)
	}
	b.client = customer
	if status, body, _ := requestCode(t, b, b.csrf(codeTokenPath)); status != http.StatusOK || body != "fictional zip" {
		t.Fatalf("closing prevented collection with the original session: %d", status)
	}
	b.client = operator
	if !strings.Contains(mustPage(t, b, detail+"da"), "Genåbn arbejdsområde") {
		t.Fatal("the closed customer cannot be reopened in Danish")
	}
}

func TestRetentionCustomerWorkspaceCannotCloseWithWorkLeft(t *testing.T) {
	b, _ := projectCodeFixture(t, false)
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_order_charges(order_id,period,identity,gross_minor,net_minor,vat_minor,state,provider_ref,settled_at)
 SELECT id,'acceptance','portal-'||id||'-acceptance',100,80,20,'settled','FICTIONAL',clock_timestamp() FROM portal_orders`)
	fixtureExec(t, migrationDB(t), lastHostingMonth)
	triageSignIn(t, b, "archive-operator", "operator-workspace", "operator")
	form := url.Values{"workspace": {"private-client-key"}, "csrf_token": {b.csrf("/portal/")}}
	if status, _ := managementNativeRequest(b, customerWorkspacePath+"/archive", form); status != http.StatusBadRequest {
		t.Fatalf("closing before handoff returned %d", status)
	}
	if page := mustPage(t, b, customerWorkspacePath+"?workspace=private-client-key&lang=da"); !strings.Contains(page, "stadig arbejde") {
		t.Fatal("missing reason to finish work first")
	}
}

func TestRetentionCustomerWorkspaceIsFoundByPersonAfterClosing(t *testing.T) {
	b := operatorWithWorkspaceCustomer(t)
	b.invite(customeridentity.DexSubject("pending-account", customeridentity.ZitadelConnectorID), "fixture-workspace", "client")
	b.invite(customeridentity.DexSubject("other-account", customeridentity.ZitadelConnectorID), "fixture-other", "client")
	if err := b.svc.LinkCustomerDirectory(&managementDirectory{profiles: func([]string) map[string]customeridentity.Profile {
		return map[string]customeridentity.Profile{
			customeridentity.DexUser(customerSubject, customeridentity.ZitadelConnectorID): {Name: "Ada Example", Email: "ada@example.test"},
			"pending-account": {Name: "Grace Example", Email: "grace@example.test"},
			"other-account":   {Name: "Alan Example", Email: "alan@example.test"},
		}
	}}); err != nil {
		t.Fatal(err)
	}
	form := workNativeForm(t, mustPage(t, b, customerWorkspacePath+"?workspace=fixture-workspace&lang=en"), "archive[?]lang=en")
	if status, _ := managementNativeRequest(b, customerWorkspacePath+"/archive?lang=en", form); status != http.StatusSeeOther {
		t.Fatalf("close: %d", status)
	}
	for _, view := range []string{"?lang=en&q=", "?view=closed&lang=en&q="} {
		for person, found := range map[string]bool{"ada example": true, "ADA@example.test": true, "grace": true, "grace@example.test": true, "alan": false, "nobody": false} {
			page := mustPage(t, b, customerWorkspacePath+view+url.QueryEscape(person))
			if strings.Contains(page, "workspace=fixture-workspace") != found {
				t.Errorf("%s%s: the closed customer should be found: %v", view, person, found)
			}
		}
	}
}

func TestRetentionCustomerWorkspaceReturnsToTheDirectory(t *testing.T) {
	b := operatorWithWorkspaceCustomer(t)
	const detail = customerWorkspacePath + "?workspace=fixture-workspace&lang=da"
	const closePath = customerWorkspacePath + "/archive?lang=da"
	const reopen = customerWorkspacePath + "/reopen?lang=da"
	form := workNativeForm(t, mustPage(t, b, detail), "archive[?]lang=da")
	b.invite("fictional", "fixture-other", "client")
	if status, _ := managementNativeRequest(b, closePath, form); status != http.StatusSeeOther {
		t.Fatalf("close: %d", status)
	}
	if active := mustPage(t, b, customerWorkspacePath+"?lang=da"); strings.Contains(active, "fixture-workspace") ||
		!strings.Contains(active, "fixture-other") || !strings.Contains(active, ">Lukkede</a>") {
		t.Fatal("closing did not move just this workspace out of Active")
	}
	for lang, heading := range map[string]string{"en": "Closed workspaces", "da": "Lukkede arbejdsområder"} {
		both := mustPage(t, b, customerWorkspacePath+"?q=fixture&lang="+lang)
		active, closed, ok := strings.Cut(both, heading)
		if !ok || !strings.Contains(active, "fixture-other") || !strings.Contains(closed, "fixture-workspace") ||
			strings.Contains(active, "fixture-workspace") || strings.Contains(closed, "fixture-other") {
			t.Errorf("%s search did not separate the lists", lang)
		}
	}
	closed := mustPage(t, b, customerWorkspacePath+"?view=closed&lang=en")
	if !strings.Contains(closed, ">Active</a>") || !strings.Contains(closed, "workspace=fixture-workspace") || strings.Contains(closed, "Retention ends") {
		t.Fatal("the directory mark should not start retention or hide the link back")
	}
	undo := workNativeForm(t, mustPage(t, b, detail), "reopen[?]lang=da")
	if status, _ := managementNativeRequest(b, reopen, undo); status != http.StatusSeeOther ||
		!strings.Contains(mustPage(t, b, customerWorkspacePath), "fixture-workspace") {
		t.Fatalf("reopen: %d", status)
	}
	if status, _ := managementNativeRequest(b, closePath, form); status != http.StatusSeeOther {
		t.Fatalf("second close: %d", status)
	}
	if status, _ := managementNativeRequest(b, reopen, undo); status != http.StatusBadRequest {
		t.Fatalf("an old page undid a later close: %d", status)
	}
	var audited bool
	err := b.pool.QueryRow(t.Context(), `SELECT count(*)=3 AND bool_and(actor_kind='operator' AND actor_subject=$1)
 FROM portal_operator_audit WHERE action IN ('workspaces.archived','workspaces.reopened')
 AND target='fixture-workspace' AND outcome='allowed'`, operatorSubject).Scan(&audited)
	if err != nil || !audited {
		t.Fatalf("operator attribution: %v", err)
	}
}

func TestRetentionCustomerWorkspaceNeedsTheCurrentOperator(t *testing.T) {
	b := newBrowserFixture(t)
	b.as(customerSubject)
	b.finish(b.startInvited(customerSubject, "fixture-workspace", "client"))
	form := url.Values{"workspace": {"fixture-workspace"}, "csrf_token": {b.csrf("/portal/")}}
	token := fixtureAgentToken(t, b, linkFixtureAgent(t, b, []string{"workspaces.create"}))
	for _, path := range []string{customerWorkspacePath + "/archive", customerWorkspacePath + "/reopen"} {
		if status, _ := managementNativeRequest(b, path, form); status != http.StatusForbidden {
			t.Fatalf("customer status: %d", status)
		}
		if status, _, _ := agentRequest(t, b, agentClient(b), http.MethodPost, path, token); status != http.StatusForbidden && status != http.StatusUnauthorized {
			t.Fatalf("agent status: %d", status)
		}
	}
	var changed bool
	err := b.pool.QueryRow(t.Context(), `SELECT public.portal_archive_workspace(issuer,subject,incarnation,client_id,NULL)
 FROM portal_memberships WHERE client_id='fixture-workspace'`).Scan(&changed)
	if err != nil || changed {
		t.Fatalf("a client membership reached the archive function: %v", err)
	}
	if _, err := b.pool.Exec(t.Context(), `DELETE FROM portal_workspace_archives`); err == nil {
		t.Fatal("the web role can undo an archive without an operator")
	}
}

package identity

// cspell:words tilbud oprettet projekt projektet projektets beskrivelse forespørgsel accepteret bestilling allerede opret

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

const startProjectForm = customerWorkspacePath + "?workspace=private-client-key&view=" + startProjectView

// startProjectFixture signs an operator in. The customer has a workspace and has asked for nothing.
func startProjectFixture(t *testing.T) *browserFixture {
	t.Helper()
	b := newBrowserFixture(t)
	acceptanceFlags(t, b, true, true, true, true, true, true)
	enroll(t, b.svc, b.f, "project-client", "private-client-key", "client")
	triageSignIn(t, b, "project-operator", "operator-workspace", "operator")
	return b
}

// projectForm fills in the form as the operator's page sends it.
func projectForm(t *testing.T, b *browserFixture) url.Values {
	t.Helper()
	page := mustPage(t, b, startProjectForm+"&lang=en")
	return url.Values{
		"csrf_token": {html.UnescapeString(csrfInput.FindStringSubmatch(page)[1])}, "workspace": {"private-client-key"},
		"submission_key": {regexp.MustCompile(`name="submission_key" value="([^"]+)"`).FindStringSubmatch(page)[1]},
		"product":        {"website"}, "title": {"Fictional studio site"}, "brief": {"Show the classes\r\nand the prices"},
		"request_hosting": {"include"}, "customer_language": {"da"},
	}
}

func startedProjects(t *testing.T, b *browserFixture) (count int) {
	t.Helper()
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_requests WHERE started_by_operator`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

// startFixtureProject sends the form and returns the operator's page for the new project.
func startFixtureProject(t *testing.T, b *browserFixture, form url.Values) (page, id string) {
	t.Helper()
	status, body, header := b.navigate(t, "POST", startProjectPath+"?lang=en", form, "")
	target, err := url.Parse(header.Get("Location"))
	if status != http.StatusSeeOther || err != nil {
		t.Fatalf("start project: %d %s", status, body)
	}
	id = strings.TrimPrefix(target.Path, "/portal/operator/requests/")
	if !opaqueRequestID.MatchString(id) || target.Query().Get("lang") != "en" {
		t.Fatalf("the operator was sent to %q", header.Get("Location"))
	}
	return target.Path, id
}

func TestTheOperatorStartsAProjectThatTheCustomerOnlyAccepts(t *testing.T) {
	b := startProjectFixture(t)
	workspace := customerWorkspacePath + "?workspace=private-client-key&lang="
	expectText(t, mustPage(t, b, workspace+"en"), "Start project</a>")
	expectText(t, mustPage(t, b, workspace+"da"), "Start projekt</a>")
	expectText(t, mustPage(t, b, startProjectForm+"&lang=da"), "Start et projekt", "Kundens sprog", "view="+startProjectView)

	form := projectForm(t, b)
	path, id := startFixtureProject(t, b, form)
	if again, _ := startFixtureProject(t, b, form); again != path || startedProjects(t, b) != 1 {
		t.Fatal("sending the form twice did not keep one project")
	}
	for field, value := range map[string]string{"title": "Another title", "customer_language": "en"} {
		changed := cloneValues(form)
		changed.Set(field, value)
		status, page, _ := b.navigate(t, "POST", startProjectPath+"?lang=en", changed, "")
		if status != http.StatusConflict || startedProjects(t, b) != 1 {
			t.Fatalf("another %s with the same key: %d", field, status)
		}
		expectText(t, page, "Either it already exists")
	}
	expectText(t, mustPage(t, b, path+"?lang=en"), "Created by Devantler Tech", "Fictional studio site", "Managed hosting")
	expectText(t, mustPage(t, b, path+"?lang=da"), "Oprettet af Devantler Tech")
	expectText(t, mustPage(t, b, "/portal/operator/audit?lang=en"), "Start project for customer", "Fictional studio site")
	var brief, language string
	if err := b.pool.QueryRow(t.Context(), `SELECT brief,language FROM portal_requests WHERE id=$1 AND client_id='private-client-key'`, id).Scan(&brief, &language); err != nil ||
		brief != "Show the classes\nand the prices" || language != "da" {
		t.Fatalf("stored %q in %q: %v", brief, language, err)
	}

	operator := b.client
	customer := triageSignIn(t, b, "project-owner", "private-client-key", "client")
	request := "/portal/requests/" + id
	expectText(t, mustPage(t, b, request+"?lang=en"), "Proposal on its way", "Devantler Tech created this project for you", "Created by Devantler Tech")
	expectText(t, mustPage(t, b, request+"?lang=da"), "Tilbud på vej", "Devantler Tech har oprettet projektet for dig", "Beskrivelse")
	expectText(t, mustPage(t, b, "/portal/?lang=en"), "Fictional studio site", "Proposal on its way")

	b.client = operator
	offer := proposalFormFor(t, b, id)
	if status, _, _ := b.request("POST", path+"/proposals", offer, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("save the offer: %d", status)
	}
	share := url.Values{"csrf_token": {offer.Get("csrf_token")}, "submission_key": {secret()}, "expected_event": {"0"},
		"expected_proposal": {"1"}, "proposal_version": {"1"}, "action": {"share"}, "lang": {"en"}}
	if status, _, _ := b.request("POST", path+"/proposal-visibility", share, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("share the offer: %d", status)
	}

	b.client = customer
	page := mustPage(t, b, request+"?lang=en")
	expectText(t, page, "Proposal ready for review", "<summary>Project description</summary>")
	if strings.Contains(page, "Your original request") {
		t.Error("the customer is told that they wrote the request")
	}
	status, page, _ := b.request("POST", request+"/proposal-review", acceptanceReviewForm(t, b), b.site.URL)
	key := regexp.MustCompile(`name="context_key" value="([^"]+)"`).FindStringSubmatch(page)
	if status != http.StatusOK || len(key) != 2 {
		t.Fatalf("review the offer: %d", status)
	}
	accept := url.Values{"csrf_token": {html.UnescapeString(csrfInput.FindStringSubmatch(page)[1])}, "context_key": {key[1]}, "confirm": {"yes"}, "lang": {"en"}}
	if status, _, _ := b.request("POST", request+"/proposal-acceptance", accept, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("accept the offer: %d", status)
	}
	expectText(t, mustPage(t, b, request+"?lang=en"), "Acceptance recorded")
}

func TestStartingAProjectRefusesWrongInput(t *testing.T) {
	b := startProjectFixture(t)
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_workspaces(id) VALUES('closed-workspace');
 INSERT INTO portal_workspace_settings(workspace_id,closed_at) VALUES('closed-workspace',now())`)
	form := projectForm(t, b)
	for name, change := range map[string][2]string{
		"no title":                  {"title", " "},
		"long title":                {"title", strings.Repeat("a", 121)},
		"no description":            {"brief", ""},
		"unknown type":              {"product", "house"},
		"other work with hosting":   {"product", "other"},
		"unknown hosting":           {"request_hosting", "some"},
		"no language":               {"customer_language", ""},
		"no key":                    {"submission_key", ""},
		"feature of a project":      {"project_order", secret()},
		"unknown field":             {"price", "0"},
		"unknown workspace":         {"workspace", "no-such-workspace"},
		"closed workspace":          {"workspace", "closed-workspace"},
		"the operator's workspace":  {"workspace", "operator-workspace"},
		"the company's workspace":   {"workspace", operatorWorkspace},
		"retired preview workspace": {"workspace", previewWorkspace},
	} {
		wrong := cloneValues(form)
		wrong.Set(change[0], change[1])
		status, page, _ := b.navigate(t, "POST", startProjectPath+"?lang=da", wrong, "")
		if status != http.StatusBadRequest || !strings.Contains(page, "Projektet blev ikke oprettet") {
			t.Errorf("%s: %d", name, status)
		}
	}
	for _, workspace := range []string{"closed-workspace", "operator-workspace", operatorWorkspace, ""} {
		if status, _, _ := b.request("GET", customerWorkspacePath+"?view="+startProjectView+"&workspace="+url.QueryEscape(workspace), nil, ""); status == http.StatusOK {
			t.Errorf("the form opened for %q", workspace)
		}
	}
	if count := startedProjects(t, b); count != 0 {
		t.Errorf("%d projects were started", count)
	}
}

// A description of 1,200 characters is allowed, whatever it takes to send them.
func TestAProjectKeepsALongDescription(t *testing.T) {
	b := startProjectFixture(t)
	form := projectForm(t, b)
	form.Set("brief", strings.Repeat("🎨", 1200))
	_, id := startFixtureProject(t, b, form)
	var length int
	if err := b.pool.QueryRow(t.Context(), `SELECT char_length(brief) FROM portal_requests WHERE id=$1`, id).Scan(&length); err != nil || length != 1200 {
		t.Fatalf("stored %d characters: %v", length, err)
	}
}

func TestOnlyACurrentOperatorStartsAProject(t *testing.T) {
	b := startProjectFixture(t)
	form := projectForm(t, b)
	fixtureExec(t, migrationDB(t), `UPDATE portal_memberships SET revoked=true WHERE subject='project-operator'`)
	if status, _, _ := b.navigate(t, "POST", startProjectPath, form, ""); status < 400 {
		t.Errorf("a former operator: %d", status)
	}
	triageSignIn(t, b, "project-owner", "private-client-key", "client")
	form.Set("csrf_token", b.csrf("/portal/contact"))
	if status, _, _ := b.navigate(t, "POST", startProjectPath, form, ""); status != http.StatusForbidden {
		t.Errorf("a customer: %d", status)
	}
	// An agent is refused as a mere reader of the portal, also with a mistake in its grants.
	agent := linkFixtureAgent(t, b, nil)
	b.svc.agents.subjects[agent].grants[startProjectAction] = true
	if status, _, _ := agentRequest(t, b, b.site.Client(), "POST", startProjectPath, fixtureAgentToken(t, b, agent)); status != http.StatusForbidden {
		t.Errorf("an agent: %d", status)
	}
	if rows := b.auditRows(); rows[len(rows)-1] != "agent portal.view refused" {
		t.Errorf("the agent's attempt was recorded as %q", rows[len(rows)-1])
	}
	if count := startedProjects(t, b); count != 0 {
		t.Errorf("%d projects were started", count)
	}
}

// With hosting, one project is worked on at a time, whoever starts the next one.
func TestAStartedProjectWaitsForTheHostedCustomersCurrentOne(t *testing.T) {
	b := billingFixture(t)
	fundFixtureRequest(t, proposalRequestID)
	triageSignIn(t, b, "project-operator", "operator-workspace", "operator")
	status, page, _ := b.navigate(t, "POST", startProjectPath+"?lang=en", projectForm(t, b), "")
	if status != http.StatusConflict || startedProjects(t, b) != 0 {
		t.Fatalf("a second project: %d", status)
	}
	expectText(t, page, "another project that has not been delivered yet")
}

// The operator knows about their own project. What the customer does with it is still news.
func TestAStartedProjectIsOrderedAsUsual(t *testing.T) {
	b, m := operatorMailFixture(t)
	fixtureExec(t, migrationDB(t), `UPDATE portal_requests SET started_by_operator=true`)
	placeEarlyStartOrder(t, b)
	deliverFixtureMail(t, b, m)
	assertOperatorSubjects(t, m, "Et tilbud er accepteret", "Ny bestilling i portalen")
}

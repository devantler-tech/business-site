package identity

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestCustomerHomeOpensTheProjectWithItsOwnActions(t *testing.T) {
	b, customer, operator := hostedWebsiteFixture(t)
	saveWebsite(t, b, fixtureWebsite, http.StatusSeeOther)
	flags := append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress", "portal-hosted-website-check", "portal-pace-work")
	setFixturePortalFlags(t, b, flags, []any{true, true, true, true, true, true, true, true, true, true})
	b.client = customer
	project := "/portal/requests/" + proposalRequestID
	check := func(single bool) {
		t.Helper()
		for _, tc := range []struct{ lang, projects, visit, change, next string }{
			{"en", "Your projects", "Visit website", "Ask for a change", "Next payment"},
			{"da", "Dine projekter", "Se hjemmeside", "Bed om en ændring", "Næste betaling"},
		} {
			title := tc.projects
			if single {
				title = "Fictional proposal request"
			}
			body := mustPage(t, b, "/portal/?lang="+tc.lang)
			add := "/portal/requests/new?lang=" + tc.lang + "&project=" + proposalRequestID
			expectText(t, body, "<h1>"+title+"</h1>", `href="`+fixtureWebsite+`"`, tc.visit, tc.change, tc.next, dkk(tc.lang, 99),
				`href="`+project+"?lang="+tc.lang+`#order-payment"`,
				`href="`+strings.ReplaceAll(add, "&", "&amp;")+`"`)
			if !single && strings.Count(body, `class="project-next"`) != 3 {
				t.Fatal("each project must have its own card")
			}
			expectText(t, body, `class="button" href="`+fixtureWebsite, `class="button operator-secondary" href="`+strings.ReplaceAll(add, "&", "&amp;"),
				`class="home-payment" href="`+project+"?lang="+tc.lang+`#order-payment">`+tc.next)
			selection := workNativeForm(t, mustPage(t, b, add), "requests")
			if selection.Get("project_order") == "" || selection.Get("product") != "app" {
				t.Fatal("the change link lost its project")
			}
		}
	}
	check(true)
	b.client = operator
	q := &queueFixture{browserFixture: b, owner: migrationDB(t), operator: authenticateExistingMember(t, b, "website-operator")}
	q.project(t, secret(), "private-client-key", time.Now())
	fixtureExec(t, q.owner, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
 VALUES($1,'private-client-key',$1,'website','Third website','Fictional request')`, secret())
	b.client = customer
	check(false)
	for _, flag := range []int{8, 9} {
		active := []any{true, true, true, true, true, true, true, true, true, true}
		active[flag] = false
		setFixturePortalFlags(t, b, flags, active)
		page := mustPage(t, b, "/portal/?lang=en")
		if strings.Contains(page, fixtureWebsite) != (flag != 8) || strings.Contains(page, "&amp;project="+proposalRequestID) != (flag != 9) {
			t.Errorf("the website and change links did not keep their own gates with %s disabled", flags[flag])
		}
	}
	setFixturePortalFlags(t, b, flags, []any{true, true, true, true, true, true, true, true, true, true})
	status, body := requestAfterReadRevocation(t, b, "LEFT JOIN portal_hosted_websites", "/portal/?lang=en", "consent-client")
	if status != http.StatusForbidden || strings.Contains(body, fixtureWebsite) || strings.Contains(body, "Fictional proposal request") {
		t.Fatal("Home disclosed a project after its member lost access")
	}
}

func TestCustomerHomeKeepsAProjectVisibleBehindItsChanges(t *testing.T) {
	b, order := paceRequestFixture(t)
	for range 3 {
		submitPaceRequest(t, b, order)
	}
	for _, path := range []string{"/portal/", "/portal/requests/" + proposalRequestID} {
		page := mustPage(t, b, path+"?lang=en")
		expectText(t, page, "<h1>Fictional proposal request</h1>", "Ask for a change", `&amp;project=`+proposalRequestID+`"`)
	}
}

func TestCustomerOrderedProjectSectionsUseBookmarks(t *testing.T) {
	b, customer, _ := hostedWebsiteFixture(t)
	saveWebsite(t, b, fixtureWebsite, http.StatusSeeOther)
	recordDelivery(t, b, "complete")
	b.client = customer
	for _, lang := range []string{"en", "da"} {
		page := mustPage(t, b, progressCustomerPath+"?lang="+lang)
		for _, anchor := range []string{"project", "project-progress", "order-payment", "project-feedback", "billing-end"} {
			expectText(t, page, `id="`+anchor+`"`, `href="#`+anchor+`"`)
		}
		_, project, found := strings.Cut(page, `id="project" tabindex="-1" data-first="yes">`)
		history := strings.Index(project, `class="order-history order-terms"`)
		ending := strings.Index(project, `href="#billing-end"`)
		if !found || history < 0 || ending <= history || strings.Index(page, `href="#project"`) > strings.Index(page, `href="#project-progress"`) {
			t.Fatal("Project must be the first tab and group history before End or cancel")
		}
		expectText(t, page, `href="`+fixtureWebsite+`"`, `id="hosted-website"`, `id="project-details"`, `class="project-pane" id="project-feedback"`)
	}
}

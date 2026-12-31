package identity

// cspell:words adressen besked fået første hjemmeside hjemmesiden hostede lidt løsning nå sidst svar svarede svarer tjek tjekker tjekket tilgængeligt uden

import (
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/websitecheck"
)

const reachabilityMarker = "data-project-reachability"

var reachabilityParagraph = regexp.MustCompile(`<p\b[^>]*\b` + reachabilityMarker + `\b[^>]*>[\s\S]*?</p>`)

func reachabilityFlags(t *testing.T, b *browserFixture, checker, presentation any) {
	t.Helper()
	setFixturePortalFlags(t, b,
		append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress", "portal-hosted-website-check", "portal-hosted-application-reachability"),
		[]any{true, true, true, true, true, true, true, true, checker, presentation})
}

func requireReachability(t *testing.T, page, address, message string, times ...time.Time) string {
	t.Helper()
	expectText(t, page, `href="`+address+`"`, `>`+address+`</a>`)
	paragraphs := reachabilityParagraph.FindAllString(page, -1)
	if len(paragraphs) != 1 {
		t.Fatalf("expected one reachability paragraph, got %d", len(paragraphs))
	}
	status := html.UnescapeString(paragraphs[0])
	expectText(t, status, message)
	if count := strings.Count(status, `<time `); count != len(times) {
		t.Errorf("reachability had %d timestamps, want %d", count, len(times))
	}
	rest := status
	for _, at := range times {
		timestamp := `<time datetime="` + at.UTC().Format("2006-01-02T15:04:05Z") + `"`
		var found bool
		_, rest, found = strings.Cut(rest, timestamp)
		if !found {
			t.Errorf("reachability timestamps omitted or misplaced %s", timestamp)
		}
	}
	return status
}

func TestHostedWebsiteCheckServesApplicationReachability(t *testing.T) {
	b, customer, operator := hostedWebsiteFixture(t)
	owner := migrationDB(t)
	appPage := func(lang string) string {
		t.Helper()
		return mustPage(t, b, codeCustomerPath+"?lang="+lang)
	}
	checkApp := func(english, danish string, times ...time.Time) {
		t.Helper()
		for _, localized := range []struct{ lang, heading, message string }{
			{"en", "Your hosted application", english},
			{"da", "Din hostede løsning", danish},
		} {
			page := appPage(localized.lang)
			expectText(t, page, `id="website-title">`+localized.heading+`</h2>`)
			requireReachability(t, page, fixtureWebsite, localized.message, times...)
		}
	}
	noStatus := func(page string) {
		t.Helper()
		if strings.Contains(page, reachabilityMarker) || strings.Contains(page, fixtureWebsite) {
			t.Error("the page exposed an unavailable address or its reachability")
		}
	}

	reachabilityFlags(t, b, true, true)
	b.client = customer
	noStatus(appPage("en"))
	b.client = operator
	saveWebsite(t, b, fixtureWebsite, http.StatusSeeOther)
	b.client = customer
	checkApp("The address check is unavailable.", "Tjekket af adressen er ikke tilgængeligt.")
	websiteInterval(t, b, websitecheck.Answered)
	var checked time.Time
	if err := b.pool.QueryRow(t.Context(), `SELECT checked_at FROM portal_hosted_websites WHERE request_id=$1`, proposalRequestID).Scan(&checked); err != nil {
		t.Fatal(err)
	}

	for _, flag := range []any{nil, false, "true"} {
		reachabilityFlags(t, b, true, flag)
		for _, localized := range []struct{ lang, message string }{
			{"en", "The website answers."},
			{"da", "Hjemmesiden svarer."},
		} {
			page := appPage(localized.lang)
			expectText(t, page, fixtureWebsite, `<p role="status">`+localized.message)
			if strings.Contains(page, reachabilityMarker) {
				t.Fatalf("flag %v rendered the new %s status", flag, localized.lang)
			}
		}
	}
	reachabilityFlags(t, b, false, true)
	noStatus(appPage("en"))
	reachabilityFlags(t, b, true, true)
	checkApp("The address answered.", "Adressen svarede.", checked)

	// Give each stored observation a distinct time without waiting for the worker.
	first, latest := checked.Add(-4*time.Minute), checked.Add(-1*time.Minute)
	fixtureExec(t, owner, `UPDATE portal_hosted_websites SET checked_at=$2 WHERE request_id=$1`, proposalRequestID, checked.Add(-12*time.Minute))
	checkApp("The address check is unavailable.", "Tjekket af adressen er ikke tilgængeligt.")
	fixtureExec(t, owner, `UPDATE portal_hosted_websites SET result='failed',checked_at=$2,failed_since=$2 WHERE request_id=$1`, proposalRequestID, first)
	checkApp("We couldn’t reach the address. We’ll check again shortly.", "Vi kunne ikke nå adressen. Vi tjekker igen om lidt.", first)
	fixtureExec(t, owner, `UPDATE portal_hosted_websites SET down=true,incident=1,checked_at=$2 WHERE request_id=$1`, proposalRequestID, latest)
	for _, localized := range []struct{ lang, incident, notified, lastChecked string }{
		{"en", "We couldn’t reach the address. First failed check", "We’ve been told.", "Last checked"},
		{"da", "Vi kunne ikke nå adressen. Første tjek uden svar", "Vi har fået besked.", "Sidst tjekket"},
	} {
		status := requireReachability(t, appPage(localized.lang), fixtureWebsite, localized.incident, first, latest)
		expectText(t, status, localized.notified, localized.lastChecked)
	}
	fixtureExec(t, owner, `UPDATE portal_hosted_websites SET result='answered',checked_at=$2,failed_since=NULL,down=false WHERE request_id=$1`, proposalRequestID, checked)
	checkApp("The address answered.", "Adressen svarede.", checked)

	// A second project in this workspace has its own address. The integration
	// in another workspace has the same address as the app and its own result.
	const (
		websiteRequest     = "BBBBBBBBBBBBBBBBBBBBBBBBBB"
		integrationRequest = "CCCCCCCCCCCCCCCCCCCCCCCCCC"
		websiteAddress     = "https://store.example.org/"
	)
	q := &queueFixture{browserFixture: b, owner: owner, operator: authenticateExistingMember(t, b, "website-operator")}
	q.project(t, websiteRequest, "private-client-key", checked)
	q.project(t, integrationRequest, "integration-workspace", checked)
	fixtureExec(t, owner, `UPDATE portal_requests SET product='service' WHERE id=$1`, integrationRequest)
	fixtureExec(t, owner, `INSERT INTO portal_hosted_websites(request_id,client_id,address)
 SELECT id,client_id,CASE WHEN id=$1 THEN $3 ELSE $4 END FROM portal_requests WHERE id IN ($1,$2)`,
		websiteRequest, integrationRequest, websiteAddress, fixtureWebsite)
	fixtureExec(t, owner, `UPDATE portal_hosted_websites SET result='answered',checked_at=$2 WHERE request_id=$1`, websiteRequest, latest)
	projectPath := func(id string) string { return "/portal/requests/" + id + "?lang=en" }
	b.client = customer
	page := mustPage(t, b, projectPath(websiteRequest))
	requireReachability(t, page, websiteAddress, "The address answered.", latest)
	if strings.Contains(page, fixtureWebsite) {
		t.Error("the website page exposed another project’s address")
	}
	requireReachability(t, appPage("en"), fixtureWebsite, "The address answered.", checked)
	assertDenied := func(id string) {
		t.Helper()
		status, body, _ := b.request(http.MethodGet, projectPath(id), nil, "")
		if status != http.StatusNotFound {
			t.Errorf("the request outside the customer's workspace returned %d", status)
		}
		noStatus(body)
	}
	assertDenied(integrationRequest)
	assertDenied("DDDDDDDDDDDDDDDDDDDDDDDDDD")
	triageSignIn(t, b, "integration-customer", "integration-workspace", "client")
	page = mustPage(t, b, projectPath(integrationRequest))
	requireReachability(t, page, fixtureWebsite, "The address check is unavailable.")
	assertDenied(proposalRequestID)

	fixtureExec(t, owner, `INSERT INTO portal_order_ends(order_id,last_month,source)
 SELECT id,date_trunc('month',now() AT TIME ZONE 'Europe/Copenhagen')-interval '1 month','stripe'
 FROM portal_orders WHERE request_id=$1`, proposalRequestID)
	b.client = customer
	noStatus(appPage("en"))
}

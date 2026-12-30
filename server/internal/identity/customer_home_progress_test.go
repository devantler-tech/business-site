package identity

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestCustomerHomeShowsTheCurrentProjectProgress(t *testing.T) {
	b := projectHandoffFixture(t)
	owner := migrationDB(t)
	seedProjectHandoffReady(t, owner)
	operatorPath := "/portal/operator/requests/" + proposalRequestID
	clientPath := "/portal/requests/" + proposalRequestID

	check := func(lang, want string, progress bool) {
		t.Helper()
		expectedPath := clientPath + "?lang=" + lang
		if progress {
			expectedPath += "#project-progress"
		}
		status, body, _ := b.request(http.MethodGet, "/portal/?lang="+lang, nil, "")
		_, afterLink, linked := strings.Cut(body, `href="`+expectedPath+`">`)
		row, _, closed := strings.Cut(afterLink, "</a>")
		if status != http.StatusOK || !linked || !closed ||
			!strings.Contains(body, "<h1>Fictional proposal request</h1>") || !strings.Contains(row, want) ||
			strings.Contains(body, handoffReference) || strings.Contains(body, handoffNote) {
			t.Errorf("overview did not show %q with the correct project link and no private evidence: HTTP %d", want, status)
		}
	}

	signedInProjectCustomerView(b, clientPath)
	check("en", "We’re reviewing the work", true)
	check("da", "Arbejdet gennemgås", true)

	b.signOut()
	b.as("handoff-operator")
	b.finish(b.start())
	status, body, _ := b.request(http.MethodGet, operatorPath, nil, "")
	if status != http.StatusOK {
		t.Fatalf("operator could not open the project: HTTP %d", status)
	}
	form := projectHandoffForm(t, b, operatorPath, body)
	if status, _, _ := b.request(http.MethodPost, operatorPath+"/handoff", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("operator could not confirm delivery: HTTP %d", status)
	}
	signedInProjectCustomerView(b, clientPath)
	check("en", "Delivered, hosting runs", true)
	check("da", "Leveret, hosting kører", true)

	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress"),
		[]any{true, true, true, true, true, true, true, false})
	check("en", "Order recorded", false)
	if _, body, _ := b.request(http.MethodGet, "/portal/", nil, ""); strings.Contains(body, "Delivered, hosting runs") {
		t.Fatal("the overview exposed delivery with project progress off")
	}
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress"),
		[]any{true, true, true, true, true, true, true, true})
	b.signOut()
	triageSignIn(t, b, "other-overview-progress-client", "other-overview-progress-workspace", "client")
	if status, body, _ := b.request(http.MethodGet, "/portal/", nil, ""); status != http.StatusOK ||
		strings.Contains(body, "Delivered, hosting runs") || strings.Contains(body, "Fictional proposal request") {
		t.Fatal("another workspace's project was shown on the overview", status)
	}
}

func TestCustomerHomeRechecksAccessAfterReadingProjectProgress(t *testing.T) {
	b := projectHandoffFixture(t)
	seedProjectHandoffReady(t, migrationDB(t))
	signedInProjectCustomerView(b, "/portal/requests/"+proposalRequestID)
	pause := installCompletedRead(t, b, "SELECT o.request_id,COALESCE(h.outcome")
	release := onceRelease(pause.release)
	result, _ := startBrowserRequest(t, b, http.MethodGet, "/portal/", nil, "", release)
	select {
	case <-pause.blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("the overview did not reach the progress read checkpoint")
	}
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress"),
		[]any{true, true, true, true, true, true, true, false})
	release()
	select {
	case got := <-result:
		if got.status != http.StatusForbidden || strings.Contains(got.body, "Fictional proposal request") {
			t.Fatal("the overview returned project progress after the release switch closed", got.status)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the overview did not finish after the progress switch closed")
	}
}

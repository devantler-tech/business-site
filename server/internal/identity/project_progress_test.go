package identity

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestOperatorPublishesCustomerProgress(t *testing.T) {
	b := billingFixture(t)
	placeInvoiceOrder(t, b)
	clientPath := "/portal/requests/" + proposalRequestID
	operatorPath := "/portal/operator/requests/" + proposalRequestID

	b.signOut()
	triageSignIn(t, b, "progress-operator", "operator-workspace", "operator")
	status, body, _ := b.request(http.MethodGet, operatorPath+"?lang=en", nil, "")
	if status != http.StatusOK || strings.Contains(body, "Publish update") {
		t.Fatal("progress was visible with the release switch off", status)
	}

	switchProgress := func(enabled bool) {
		names := append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress")
		setFixturePortalFlags(t, b, names, []any{true, true, true, true, true, true, true, enabled})
	}
	switchProgress(true)
	status, body, _ = b.request(http.MethodGet, operatorPath+"?lang=en", nil, "")
	_, form, ok := strings.Cut(body, `id="project-progress"`)
	key := regexp.MustCompile(`name="progress_key" value="([A-Z2-7]{26})"`).FindStringSubmatch(form)
	if status != http.StatusOK || !ok || len(key) != 2 || !strings.Contains(form, "Publish update") ||
		strings.Contains(body, `id="order-to-work-start"`) {
		t.Fatal("the current operator could not open progress publishing", status)
	}
	input := url.Values{
		"csrf_token": {b.csrf(operatorPath)}, "lang": {"en"}, "progress_key": {key[1]},
		"expected_revision": {"0"}, "stage": {"in-progress"},
	}
	for range 2 {
		if status, _, _ := b.request(http.MethodPost, operatorPath+"/progress", input, b.site.URL); status != http.StatusSeeOther {
			t.Fatal("publication or its exact retry was refused", status)
		}
	}
	for _, trial := range []struct{ lang, label string }{
		{"en", "Order to work start"},
		{"da", "Fra bestilling til opstart"},
	} {
		status, body, _ = b.request(http.MethodGet, operatorPath+"?lang="+trial.lang, nil, "")
		if status != http.StatusOK || !strings.Contains(body, `id="order-to-work-start"`) ||
			!strings.Contains(body, trial.label) || !strings.Contains(body, "Under 1 min") {
			t.Fatalf("%s operator did not see the recorded time to work start: HTTP %d", trial.lang, status)
		}
	}
	input.Set("progress_key", secret())
	setProgressStage(input, progressReadyReview)
	if status, body, _ := b.request(http.MethodPost, operatorPath+"/progress", input, b.site.URL); status != http.StatusConflict ||
		!strings.Contains(body, operatorPath+"?lang=en#project-progress") {
		t.Fatal("the stale form was not refused with a way back to the request", status)
	}
	input.Set("expected_revision", "1")
	input.Set("stage", "delivered")
	if status, _, _ := b.request(http.MethodPost, operatorPath+"/progress", input, b.site.URL); status != http.StatusBadRequest {
		t.Fatal("progress declared delivery", status)
	}
	input.Set("stage", "ready-for-review")
	input.Set("notes", "internal text")
	if status, _, _ := b.request(http.MethodPost, operatorPath+"/progress", input, b.site.URL); status != http.StatusBadRequest {
		t.Fatal("progress allowed a field it does not know", status)
	}
	input.Del("notes")

	var concurrent sync.WaitGroup
	results := make(chan int, 2)
	for _, stage := range []projectProgressStage{progressAwaitInput, progressReadyReview} {
		form := make(url.Values)
		copyForm(form, input)
		form.Set("progress_key", secret())
		setProgressStage(form, stage)
		concurrent.Go(func() {
			status, _, _ := b.request(http.MethodPost, operatorPath+"/progress", form, b.site.URL)
			results <- status
		})
	}
	concurrent.Wait()
	close(results)
	outcomes := make(map[int]int)
	for status := range results {
		outcomes[status]++
	}
	if outcomes[http.StatusSeeOther] != 1 || outcomes[http.StatusConflict] != 1 {
		t.Fatal("competing submissions did not publish exactly one new revision", outcomes)
	}

	status, body = signedInProjectCustomerView(b, clientPath)
	if status != http.StatusOK || strings.Count(body, "Arbejdet er i gang") != 1 ||
		strings.Count(body, "Vi afventer dit svar")+strings.Count(body, "Klar til gennemgang") != 1 ||
		strings.Contains(body, "Publish update") || strings.Contains(body, `id="order-to-work-start"`) {
		t.Fatal("the customer did not see exactly two published updates", status)
	}
	input.Set("csrf_token", b.csrf(clientPath))
	input.Set("expected_revision", "2")
	setProgressStage(input, progressInProgress)
	if status, _, _ := b.request(http.MethodPost, operatorPath+"/progress", input, b.site.URL); status != http.StatusForbidden {
		t.Fatal("the customer was allowed to publish progress", status)
	}
	withdraw(t, b)

	b.signOut()
	b.as("progress-operator")
	b.finish(b.start())
	status, body, _ = b.request(http.MethodGet, operatorPath+"?lang=en", nil, "")
	if status != http.StatusOK || strings.Contains(body, "Publish update") || !strings.Contains(body, "Work in progress") {
		t.Fatal("a withdrawn project must show history without publishing", status)
	}
	input.Set("csrf_token", b.csrf(operatorPath))
	if status, _, _ := b.request(http.MethodPost, operatorPath+"/progress", input, b.site.URL); status != http.StatusConflict {
		t.Fatal("the withdrawn project accepted another update", status)
	}

	b.signOut()
	triageSignIn(t, b, "other-progress-customer", "other-progress-workspace", "client")
	if status, _, _ := b.request(http.MethodGet, clientPath+"?lang=da", nil, ""); status != http.StatusNotFound {
		t.Fatal("a different customer could see the progress", status)
	}

	b.signOut()
	b.as("consent-client")
	b.finish(b.start())
	if status, body, _ := b.request(http.MethodGet, clientPath+"?lang=da", nil, ""); status != http.StatusOK ||
		strings.Count(body, "Arbejdet er i gang") != 1 ||
		strings.Count(body, "Vi afventer dit svar")+strings.Count(body, "Klar til gennemgang") != 1 {
		t.Fatal("a refused publication changed the history", status)
	}
	switchProgress(false)
	status, body, _ = b.request(http.MethodGet, clientPath+"?lang=da", nil, "")
	if status != http.StatusOK || strings.Contains(body, "Arbejdet er i gang") {
		t.Fatal("the release switch did not suppress the published timeline", status)
	}
}

// TestOrderPageLeadsWithThePublishedStatus keeps the operator's update in plain sight. In the
// closed offer history, customers would not find it. A withdrawn order has no current status.
func TestOrderPageLeadsWithThePublishedStatus(t *testing.T) {
	now := time.Date(2027, 1, 4, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name  string
		order projectOrder
		leads bool
	}{
		{"running", projectOrder{}, true},
		{"completed", projectOrder{Completed: &now}, true},
		{"withdrawn", projectOrder{Withdrawn: &now}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := serviceQuoteClientPage("en")
			page.View, page.BillingEnabled, page.Order = "receipt", true, &tc.order
			page.Progress.Updates = []projectProgressUpdate{{Revision: 1, Stage: progressAwaitInput, At: now}}
			_, body := serviceQuoteRender(t, "requests.html", page)
			status := strings.Index(body, `id="project-progress"`)
			payment, history := strings.Index(body, `id="order-payment"`), strings.Index(body, `<details class="order-history`)
			if strings.Count(body, "Waiting for your input") != 1 || payment < 0 || history <= payment {
				t.Fatal("the order page lacks its status, payment or offer history")
			}
			if leads := status < payment; leads != tc.leads || !leads && status < history {
				t.Error("the published status is in the wrong place")
			}
		})
	}
}

func signedInProjectCustomerView(b *browserFixture, path string) (int, string) {
	b.signOut()
	b.as("consent-client")
	b.finish(b.start())
	status, body, _ := b.request(http.MethodGet, path+"?lang=da", nil, "")
	return status, body
}

func TestOperatorProgressRechecksTriageAfterReadingOrWriting(t *testing.T) {
	for _, trial := range []struct {
		name, query string
	}{
		{"publish", "INSERT INTO portal_project_progress"},
		{"retry", "SELECT p.revision=$4::bigint"},
		{"history", "SELECT p.revision,p.stage,p.recorded_at"},
	} {
		t.Run(trial.name, func(t *testing.T) {
			b := billingFixture(t)
			placeInvoiceOrder(t, b)
			triageSignIn(t, b, "progress-operator", "operator-workspace", "operator")
			setTriage := func(enabled bool) {
				setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress"),
					[]any{true, true, enabled, true, true, true, true, true})
			}
			setTriage(true)
			detail := "/portal/operator/requests/" + proposalRequestID
			form := url.Values{"csrf_token": {b.csrf(detail)}, "progress_key": {secret()},
				"expected_revision": {"0"}, "stage": {"in-progress"}, "lang": {"en"}}
			method, path, input := http.MethodPost, detail+"/progress", form
			published := 0
			if trial.name != "publish" {
				if status, _, _ := b.request(method, path, input, b.site.URL); status != http.StatusSeeOther {
					t.Fatalf("progress fixture returned %d", status)
				}
				published = 1
			}
			if trial.name == "history" {
				method, path, input = http.MethodGet, detail+"?lang=en", nil
			}
			pause := installCompletedRead(t, b, trial.query)
			release := onceRelease(pause.release)
			result, _ := startBrowserRequest(t, b, method, path, input, b.site.URL, release)
			select {
			case <-pause.blocked:
			case <-time.After(5 * time.Second):
				t.Fatal("progress did not reach the database checkpoint")
			}
			setTriage(false)
			release()
			select {
			case got := <-result:
				if got.status != http.StatusForbidden || strings.Contains(got.body, "Work in progress") {
					t.Fatalf("operator progress survived disabling triage: %d", got.status)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("progress did not finish after disabling triage")
			}
			var count int
			if err := b.pool.QueryRow(t.Context(), "SELECT count(*) FROM portal_project_progress").Scan(&count); err != nil || count != published {
				t.Fatalf("expected %d published updates, got %d: %v", published, count, err)
			}
			if published != 0 {
				b.signOut()
				b.as("consent-client")
				b.finish(b.start())
				status, body, _ := b.request(http.MethodGet, "/portal/requests/"+proposalRequestID+"?lang=en", nil, "")
				if status != http.StatusOK || !strings.Contains(body, "Work in progress") {
					t.Fatalf("operator triage closed the customer's timeline: %d", status)
				}
			}
		})
	}
}

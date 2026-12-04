package identity

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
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
	if status != http.StatusOK || !ok || len(key) != 2 || !strings.Contains(form, "Publish update") {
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
	input.Set("progress_key", secret())
	input.Set("stage", "ready-for-review")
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
		t.Fatal("progress allowed free text", status)
	}
	input.Del("notes")

	var concurrent sync.WaitGroup
	results := make(chan int, 2)
	for _, stage := range []projectProgressStage{progressAwaitInput, progressReadyReview} {
		form := make(url.Values)
		copyForm(form, input)
		form.Set("progress_key", secret())
		form.Set("stage", string(stage))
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

	b.signOut()
	b.as("consent-client")
	b.finish(b.start())
	status, body, _ = b.request(http.MethodGet, clientPath+"?lang=da", nil, "")
	if status != http.StatusOK || strings.Count(body, "Arbejdet er i gang") != 1 ||
		strings.Count(body, "Vi afventer dit svar")+strings.Count(body, "Klar til gennemgang") != 1 ||
		strings.Contains(body, "Publish update") {
		t.Fatal("the customer did not see exactly two published updates", status)
	}
	input.Set("csrf_token", b.csrf(clientPath))
	input.Set("expected_revision", "2")
	input.Set("stage", "in-progress")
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

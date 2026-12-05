package identity

import (
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestCustomerCanGiveStructuredFeedbackOnVerifiedDelivery(t *testing.T) {
	b := projectHandoffFixture(t)
	operatorPath := "/portal/operator/requests/" + proposalRequestID
	clientPath := "/portal/requests/" + proposalRequestID
	seedProjectHandoffReady(t, migrationDB(t))
	status, body, _ := b.request(http.MethodGet, operatorPath, nil, "")
	if status != http.StatusOK {
		t.Fatal("operator could not open the project", status)
	}
	handoff := projectHandoffForm(t, b, operatorPath, body)
	if status, _, _ := b.request(http.MethodPost, operatorPath+"/handoff", handoff, b.site.URL); status != http.StatusSeeOther {
		t.Fatal("operator could not confirm delivery", status)
	}
	b.signOut()
	b.as("consent-client")
	b.finish(b.start())
	status, body, _ = b.request(http.MethodGet, clientPath+"?lang=da", nil, "")
	event := regexp.MustCompile(`name="handoff_event" value="([1-9][0-9]*)"`).FindStringSubmatch(body)
	if status != http.StatusOK || len(event) != 2 || !strings.Contains(body, "Giv feedback på leveringen") {
		t.Fatal("the customer could not review the delivered project's feedback form", status)
	}
	form := url.Values{
		"csrf_token": {b.csrf(clientPath)}, "lang": {"da"}, "handoff_event": {event[1]},
		"outcome": {"problem"}, "details": {"Fictional feedback about <navigation>"},
	}
	stale, err := strconv.ParseInt(event[1], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	form.Set("handoff_event", strconv.FormatInt(stale+1, 10))
	if status, _, _ := b.request(http.MethodPost, clientPath+"/feedback", form, b.site.URL); status != http.StatusNotFound {
		t.Fatal("feedback was accepted for a different delivery", status)
	}
	form.Set("handoff_event", event[1])
	for range 2 {
		if status, _, _ := b.request(http.MethodPost, clientPath+"/feedback", form, b.site.URL); status != http.StatusSeeOther {
			t.Fatal("delivery feedback or its identical retry was refused", status)
		}
	}
	var feedbackCount int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_project_feedback`).Scan(&feedbackCount); err != nil || feedbackCount != 1 {
		t.Fatal("feedback submission and retry must retain exactly one response", feedbackCount, err)
	}
	status, body, _ = b.request(http.MethodGet, clientPath+"?lang=da", nil, "")
	const escapedNote = "Fictional feedback about &lt;navigation&gt;"
	if status != http.StatusOK || !strings.Contains(body, "Din feedback er modtaget") || strings.Count(body, escapedNote) != 1 {
		t.Fatal("the customer could not read one escaped copy of their feedback", status)
	}
	form.Set("details", "A different submission")
	if status, _, _ := b.request(http.MethodPost, clientPath+"/feedback", form, b.site.URL); status != http.StatusConflict {
		t.Fatal("a retry replaced the recorded delivery feedback", status)
	}
	b.signOut()
	triageSignIn(t, b, "other-feedback-customer", "other-feedback-workspace", "client")
	if status, body, _ := b.request(http.MethodGet, clientPath, nil, ""); status != http.StatusNotFound || strings.Contains(body, escapedNote) {
		t.Fatal("a customer could read another workspace's feedback", status)
	}
	form.Set("csrf_token", b.csrf("/portal/"))
	if status, _, _ := b.request(http.MethodPost, clientPath+"/feedback", form, b.site.URL); status != http.StatusNotFound {
		t.Fatal("a customer could give feedback on another workspace's delivery", status)
	}
	b.signOut()
	b.as("handoff-operator")
	b.finish(b.start())
	status, body, _ = b.request(http.MethodGet, operatorPath+"?lang=en", nil, "")
	if status != http.StatusOK || !strings.Contains(body, "Customer feedback") || strings.Count(body, escapedNote) != 1 {
		t.Fatal("the operator could not see the recorded feedback on the project", status)
	}
}

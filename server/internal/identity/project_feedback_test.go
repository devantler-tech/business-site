package identity

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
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
	guidance := strings.Index(body, `id="feedback-help" class="field-limit">Skriv en kort beskrivelse, hvis du har valgt et problem eller et spørgsmål.`)
	details := strings.Index(body, `<textarea id="feedback-details"`)
	if guidance < 0 || details < guidance {
		t.Fatal("the customer must see when details are required before reaching the text field")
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

func TestAgentOnlyReadsDeliveryFeedbackForAssignedProjects(t *testing.T) {
	b := projectHandoffFixture(t)
	operatorPath := "/portal/operator/requests/" + proposalRequestID
	seedProjectHandoffReady(t, migrationDB(t))
	_, page, _ := b.request(http.MethodGet, operatorPath, nil, "")
	handoff := projectHandoffForm(t, b, operatorPath, page)
	if status, _, _ := b.request(http.MethodPost, operatorPath+"/handoff", handoff, b.site.URL); status != http.StatusSeeOther {
		t.Fatal("operator could not confirm the project delivery", status)
	}
	const note = "Fictional feedback for the assigned delivery"
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_project_feedback(request_id,client_id,outcome,details)
 SELECT request_id,client_id,'problem',$2 FROM portal_project_handoffs WHERE request_id=$1`, proposalRequestID, note)
	const unassigned = "BBBBBBBBBBBBBBBBBBBBBBBBBB"
	const otherNote = "Fictional feedback for another workspace"
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
 VALUES($1,'other-feedback-workspace',$1,'app','Fictional project','Fictional brief')`, unassigned)
	seedVerifiedDelivery(t, owner, unassigned)
	fixtureExec(t, owner, `INSERT INTO portal_project_feedback(request_id,client_id,outcome,details)
 VALUES($1,'other-feedback-workspace','works',$2)`, unassigned, otherNote)
	subject := customeridentity.DexSubject(fixtureAgentAudience, "")
	const action = "projects.feedback.read"
	policy, err := json.Marshal([]any{map[string]any{
		"issuer": b.f.issuer, "subject": subject, "grants": []string{action},
		"feedback_requests": []string{proposalRequestID},
	}})
	if err != nil || b.svc.LinkAgents(t.Context(), fixtureAgentAudience, string(policy)) != nil {
		t.Fatal("agent could not be scoped to read one project's delivery feedback")
	}

	token := fixtureAgentToken(t, b, subject)
	path := operatorAPIRoot + "/projects/" + proposalRequestID + "/feedback"
	status, body, headers := agentRequest(t, b, b.site.Client(), http.MethodGet, path, token)
	if status != http.StatusOK || headers.Get("Cache-Control") != "no-store" ||
		!strings.Contains(body, note) || !strings.Contains(body, `"outcome":"problem"`) ||
		strings.Contains(body, "private-client-key") || strings.Contains(body, handoffReference) || strings.Contains(body, otherNote) {
		t.Fatal("the scoped agent did not get just the assigned delivery feedback", status)
	}
	for _, path := range []string{
		operatorAPIRoot + "/projects/" + unassigned + "/feedback",
		operatorAPIRoot + "/audit",
		operatorAPIRoot + "/offer-drafts/" + proposalRequestID,
	} {
		if status, body, _ := agentRequest(t, b, b.site.Client(), http.MethodGet, path, token); status != http.StatusForbidden ||
			strings.Contains(body, note) || strings.Contains(body, otherNote) {
			t.Fatal("delivery feedback grant exposed unrelated data", status)
		}
	}
	if status, _, _ := agentRequest(t, b, b.site.Client(), http.MethodPost, "/portal/requests/"+proposalRequestID+"/feedback", token); status != http.StatusForbidden {
		t.Fatal("the agent could submit customer feedback", status)
	}
	if status, body, _ := b.request(http.MethodGet, path, nil, ""); status != http.StatusForbidden || strings.Contains(body, note) {
		t.Fatal("a browser session reached the dedicated machine endpoint", status)
	}
	var audited bool
	if err := b.pool.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM portal_operator_audit
 WHERE actor_subject=$1 AND actor_kind='agent' AND action=$2 AND target=$3 AND outcome='allowed')`,
		subject, action, proposalRequestID).Scan(&audited); err != nil || !audited {
		t.Fatal("the scoped read did not record its actor and project", err)
	}

	provider := installReadProvider(t, b, "portal-project-progress", 2, "portal-project-progress")
	var once sync.Once
	release := func() { once.Do(func() { close(provider.release) }) }
	t.Cleanup(release)
	type preparedResponse struct {
		status int
		body   string
	}
	result := make(chan preparedResponse, 1)
	go func() {
		status, body, _ := agentRequest(t, b, b.site.Client(), http.MethodGet, path, token)
		result <- preparedResponse{status, body}
	}()
	select {
	case <-provider.blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("agent feedback did not reach its post-query check")
	}
	fixtureExec(t, migrationDB(t), `WITH workspace AS (
 INSERT INTO portal_workspaces(id) VALUES('private-client-key')
 ON CONFLICT(id) DO UPDATE SET id=excluded.id RETURNING id
)
INSERT INTO portal_workspace_settings(workspace_id,closed_at)
SELECT id,now() FROM workspace ON CONFLICT(workspace_id) DO UPDATE SET closed_at=excluded.closed_at`)
	release()
	select {
	case got := <-result:
		if got.status != http.StatusServiceUnavailable || strings.Contains(got.body, note) {
			t.Fatal("the prepared feedback escaped after the assigned workspace closed", got.status)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("agent feedback did not finish its post-query check")
	}
	if status, body, _ := agentRequest(t, b, b.site.Client(), http.MethodGet, path, token); status != http.StatusOK ||
		strings.TrimSpace(body) != `{"feedback":null}` {
		t.Fatal("the closed workspace returned recorded delivery feedback", status)
	}
}

func TestProjectFeedbackMachinePolicyRequiresItsOwnAssignments(t *testing.T) {
	const issuer = "https://login.example.invalid"
	subject := customeridentity.DexSubject(fixtureAgentAudience, "")
	for _, trial := range []struct {
		name        string
		grants      []string
		assignments any
		valid       bool
	}{
		{"assigned feedback", []string{agentProjectFeedbackRead}, []string{proposalRequestID}, true},
		{"null assignment", nil, nil, false},
		{"no assignments", []string{agentProjectFeedbackRead}, []string{}, false},
		{"wildcard assignment", []string{agentProjectFeedbackRead}, []string{"*"}, false},
		{"duplicate assignment", []string{agentProjectFeedbackRead}, []string{proposalRequestID, proposalRequestID}, false},
		{"assignment without grant", nil, []string{proposalRequestID}, false},
		{"feedback and general write", []string{agentProjectFeedbackRead, "workspaces.create"}, []string{proposalRequestID}, false},
	} {
		t.Run(trial.name, func(t *testing.T) {
			raw, err := json.Marshal([]any{map[string]any{
				"issuer": issuer, "subject": subject, "grants": trial.grants, "feedback_requests": trial.assignments,
			}})
			if err != nil {
				t.Fatal(err)
			}
			if allowed := ValidateAgents(issuer, "portal", fixtureAgentAudience, string(raw)) == nil; allowed != trial.valid {
				t.Fatalf("delivery feedback policy admission = %t, want %t", allowed, trial.valid)
			}
		})
	}
}

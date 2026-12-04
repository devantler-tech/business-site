package identity

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
)

func TestPrivateAgentCanPrepareAnAssignedOfferOnly(t *testing.T) {
	b := proposalFixture(t)
	sharingFlags(t, b, true, true, true, true, true)
	const unassigned = "BBBBBBBBBBBBBBBBBBBBBBBBBB"
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
 VALUES($1,'another-workspace',$1,'app','Unassigned project','Unassigned confidential brief')`, unassigned); err != nil {
		t.Fatal(err)
	}
	subject := customeridentity.DexSubject(fixtureAgentAudience, "")
	policy, err := json.Marshal([]any{map[string]any{
		"issuer": b.f.issuer, "subject": subject, "grants": []string{"offers.draft.read"},
		"offer_requests": []string{proposalRequestID},
	}})
	if err != nil || b.svc.LinkAgents(t.Context(), fixtureAgentAudience, string(policy)) != nil {
		t.Fatal("an agent could not be configured for one offer request")
	}
	bearer := fixtureAgentToken(t, b, subject)
	status, body, header := agentRequest(t, b, b.site.Client(), http.MethodGet,
		operatorAPIRoot+"/offer-drafts/"+proposalRequestID, bearer)
	if status != http.StatusOK || header.Get("Cache-Control") != "no-store" ||
		!strings.Contains(body, "Fictional proposal request") || !strings.Contains(body, `"oneTimeMinor":1500000`) ||
		!strings.Contains(body, `"addons":[]`) || strings.Contains(body, "private-client-key") || strings.Contains(body, "Unassigned") {
		t.Fatalf("assigned draft context was unavailable or disclosed unrelated data: %d", status)
	}
	for _, path := range []string{"/offer-drafts/" + unassigned, "/audit", "/workspaces", "/invitations"} {
		status, body, _ := agentRequest(t, b, b.site.Client(), http.MethodGet, operatorAPIRoot+path, bearer)
		if status != http.StatusForbidden || strings.Contains(body, "Unassigned") {
			t.Fatalf("scoped drafting credential could use %s: %d", path, status)
		}
	}
	if status, _, _ := agentRequest(t, b, b.site.Client(), http.MethodPost, "/portal/operator/requests/"+proposalRequestID+"/proposal-visibility", bearer); status != http.StatusForbidden {
		t.Fatalf("draft access reached the operator publishing action: %d", status)
	}
	b.signOut()
	path := operatorAPIRoot + "/offer-drafts/" + proposalRequestID
	if status, _, _ := b.request(http.MethodGet, path, nil, ""); status != http.StatusUnauthorized {
		t.Fatalf("anonymous draft read returned %d", status)
	}
	triageSignIn(t, b, "draft-customer", "private-client-key", "client")
	if status, body, _ := b.request(http.MethodGet, path, nil, ""); status != http.StatusForbidden || strings.Contains(body, "startingOffer") {
		t.Fatalf("the customer could open the operator's draft context: %d", status)
	}
	var audit int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_operator_audit
 WHERE actor_subject=$1 AND actor_kind='agent' AND action='offers.draft.read' AND target=$2 AND outcome='allowed'`,
		subject, proposalRequestID).Scan(&audit); err != nil || audit != 1 {
		t.Fatal("the audit log did not record the agent's assigned offer read")
	}
}

func TestPrivateAgentOfferPolicyCannotCombineAccess(t *testing.T) {
	const issuer = "https://login.example.invalid"
	subject := customeridentity.DexSubject(fixtureAgentAudience, "")
	for _, policy := range []struct {
		name   string
		grants []string
		ids    []string
		valid  bool
	}{
		{"exact request", []string{agentOfferDraftRead}, []string{proposalRequestID}, true},
		{"private save", []string{agentOfferDraftRead, agentOfferDraftSave}, []string{proposalRequestID}, true},
		{"private feedback", []string{agentOfferDraftRead, agentOfferFeedback}, []string{proposalRequestID}, true},
		{"save without read", []string{agentOfferDraftSave}, []string{proposalRequestID}, false},
		{"feedback without read", []string{agentOfferFeedback}, []string{proposalRequestID}, false},
		{"missing assignments", []string{agentOfferDraftRead}, nil, false},
		{"same request twice", []string{agentOfferDraftRead}, []string{proposalRequestID, proposalRequestID}, false},
		{"wildcard", []string{agentOfferDraftRead}, []string{"*"}, false},
		{"assignments without read grant", nil, []string{proposalRequestID}, false},
		{"offer and general write", []string{agentOfferDraftRead, "workspaces.create"}, []string{proposalRequestID}, false},
		{"publish grant", []string{agentOfferDraftRead, "offers.publish"}, []string{proposalRequestID}, false},
	} {
		t.Run(policy.name, func(t *testing.T) {
			raw, err := json.Marshal([]agentSubject{{Issuer: issuer, Subject: subject, Grants: policy.grants, OfferRequests: policy.ids}})
			if err != nil {
				t.Fatal(err)
			}
			if allowed := ValidateAgents(issuer, "portal", fixtureAgentAudience, string(raw)) == nil; allowed != policy.valid {
				t.Fatalf("policy admission = %t, want %t", allowed, policy.valid)
			}
		})
	}
}

func TestPrivateAgentCanSaveAQuotedDraftWithoutSharingIt(t *testing.T) {
	b := proposalFixture(t)
	subject := customeridentity.DexSubject(fixtureAgentAudience, "")
	other := customeridentity.DexSubject("another-drafting-agent", "")
	raw, err := json.Marshal([]agentSubject{
		{Issuer: b.f.issuer, Subject: subject, Grants: []string{"offers.draft.read", "offers.draft.save", "offers.draft.feedback"}, OfferRequests: []string{proposalRequestID}},
		{Issuer: b.f.issuer, Subject: other, Grants: []string{"offers.draft.read", "offers.draft.feedback"}, OfferRequests: []string{proposalRequestID}},
	})
	if err != nil || b.svc.LinkAgents(t.Context(), fixtureAgentAudience, string(raw)) != nil {
		t.Fatal("an assigned agent could not be granted draft saving")
	}
	key := secret()
	input := map[string]any{"key": key, "revision": 0, "scope": "Booking integration", "deliverables": "A date picker and appointment overview",
		"oneTimeMinor": 1520000, "monthlyMinor": 85000, "oneTimeTerms": "One scoped implementation", "monthlyTerms": "Hosting and maintenance"}
	save := func(id string, body map[string]any) int {
		t.Helper()
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, b.site.URL+operatorAPIRoot+"/offer-drafts/"+id, strings.NewReader(string(encoded)))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", "Bearer "+fixtureAgentToken(t, b, subject))
		response, err := b.site.Client().Do(request)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(io.Discard, response.Body); err != nil {
			t.Error(err)
		}
		if err := response.Body.Close(); err != nil {
			t.Error(err)
		}
		return response.StatusCode
	}
	if status := save("BBBBBBBBBBBBBBBBBBBBBBBBBB", input); status != http.StatusForbidden {
		t.Fatalf("unassigned request accepted an agent draft: %d", status)
	}
	for range 2 {
		if status := save(proposalRequestID, input); status != http.StatusOK {
			t.Fatalf("saving or retrying the agent draft returned %d", status)
		}
	}
	detail := "/portal/operator/requests/" + proposalRequestID
	status, body, _ := b.request("GET", detail+"?lang=en", nil, "")
	if status != http.StatusOK || !strings.Contains(body, "Review latest agent draft") || strings.Contains(body, "Booking integration") {
		t.Fatal("the current offer editor must offer an explicit preview of the agent draft")
	}
	status, body, _ = b.request("GET", detail+"?lang=en&draft=agent", nil, "")
	if status != http.StatusOK || !strings.Contains(body, "Starting from an agent draft") ||
		!strings.Contains(body, "Booking integration") || !strings.Contains(body, `value="15200"`) {
		t.Fatal("the operator could not load the agent suggestion into the editable offer form")
	}
	input["scope"] = "Changed scope using the same key"
	if status := save(proposalRequestID, input); status != http.StatusBadRequest {
		t.Fatalf("a retry with changed content returned %d", status)
	}
	input["key"], input["revision"] = secret(), 1
	if status := save(proposalRequestID, input); status != http.StatusBadRequest {
		t.Fatalf("saving against the wrong request revision returned %d", status)
	}
	var drafts, proposals, published, audited int
	if err := b.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_agent_offer_drafts),
 (SELECT count(*) FROM portal_proposals),(SELECT count(*) FROM portal_proposal_visibility),
 (SELECT count(*) FROM portal_operator_audit WHERE action='offers.draft.save' AND actor_kind='agent' AND outcome='allowed')`).
		Scan(&drafts, &proposals, &published, &audited); err != nil || drafts != 1 || proposals != 0 || published != 0 || audited != 2 {
		t.Fatalf("drafts=%d, proposals=%d, published=%d, audited=%d, error %v", drafts, proposals, published, audited, err)
	}
	form := workNativeForm(t, body, "proposals")
	if form.Get("agent_draft_id") == "" {
		t.Fatal("the operator form did not identify the draft it loaded")
	}
	form.Set("scope", "Booking integration")
	form.Set("deliverables", "A date picker and appointment overview")
	form.Set("one_time_dkk", "16000")
	form.Set("monthly_dkk", "850")
	form.Set("one_time_terms", "One scoped implementation")
	form.Set("monthly_terms", "Hosting and maintenance")
	form.Set("service_kind", "software")
	selected := form.Get("agent_draft_id")
	form.Set("agent_draft_id", "1f43bccd-9f4f-4f91-8bd5-1c386831093d")
	if status, _, _ := b.request("POST", detail+"/proposals", form, b.site.URL); status != http.StatusConflict {
		t.Fatalf("the draft reference must resolve to this request: %d", status)
	}
	form.Set("agent_draft_id", selected)
	if status, _, _ := b.request("POST", detail+"/proposals", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("operator could not save the reviewed prices: %d", status)
	}
	var suggested, reviewed int64
	if err := b.pool.QueryRow(t.Context(), `SELECT (d.payload->>'oneTimeMinor')::bigint,p.one_time_minor
 FROM portal_agent_offer_drafts d JOIN portal_proposals p ON p.agent_draft_id=d.review_id
 WHERE (d.request_id,d.client_id)=(p.request_id,p.client_id) AND p.version=1`).Scan(&suggested, &reviewed); err != nil ||
		suggested != 1520000 || reviewed != 1600000 {
		t.Fatalf("the saved offer did not retain the suggestion and review prices: %v", err)
	}
	feedbackPath := operatorAPIRoot + "/offer-drafts/" + proposalRequestID + "/feedback"
	status, body, headers := agentRequest(t, b, b.site.Client(), http.MethodGet, feedbackPath, fixtureAgentToken(t, b, subject))
	if status != http.StatusOK || headers.Get("Cache-Control") != "no-store" ||
		!strings.Contains(body, `"suggestedOneTimeMinor":1520000`) || !strings.Contains(body, `"reviewedOneTimeMinor":1600000`) ||
		!strings.Contains(body, `"decision":"reviewed"`) || strings.Contains(body, "Booking integration") {
		t.Fatalf("agent did not receive its own price feedback: %d", status)
	}
	status, body, _ = agentRequest(t, b, b.site.Client(), http.MethodGet, feedbackPath, fixtureAgentToken(t, b, other))
	if status != http.StatusOK || body != "[]" {
		t.Fatalf("another assigned agent saw pricing feedback that was not its own: %d", status)
	}
	acceptanceFlags(t, b, true, true, true, true, true, true)
	saveVisibility(t, b, visibilityForm(t, b, "0", "1", "1", "share"))
	triageSignIn(t, b, "agent-offer-customer", "private-client-key", "client")
	if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/proposal-decline", acceptanceForm(t, b), b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("customer could not decline the shared offer: %d", status)
	}
	status, body, _ = agentRequest(t, b, b.site.Client(), http.MethodGet, feedbackPath, fixtureAgentToken(t, b, subject))
	if status != http.StatusOK || !strings.Contains(body, `"decision":"declined"`) {
		t.Fatalf("feedback did not reflect the decision on the reviewed offer: %d", status)
	}
	editPath := "/portal/requests/" + proposalRequestID + "/edit"
	if status, _, _ := b.request(http.MethodPost, editPath, revisionForm(t, b, editPath), b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("customer could not revise the declined request: %d", status)
	}
	input["key"], input["revision"], input["scope"] = key, 0, "Booking integration"
	if status := save(proposalRequestID, input); status != http.StatusOK {
		t.Fatalf("exact retry of an already stored draft returned %d after the revision", status)
	}
	input["key"] = secret()
	if status := save(proposalRequestID, input); status != http.StatusBadRequest {
		t.Fatalf("new draft for an old revision returned %d", status)
	}
	// Reset removes the request via its real foreign key and must take drafts with it.
	pool := fixtureDB(t)
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_agent_offer_drafts`).Scan(&drafts); err != nil || drafts != 0 {
		t.Fatalf("request removal retained %d private drafts, error %v", drafts, err)
	}
}

func TestAgentOfferReadsRecheckCapabilityAfterWaiting(t *testing.T) {
	for _, step := range []struct {
		name, suffix, table string
		flags               []any
	}{
		{"brief query", "", "portal_requests", []any{true, false, true, true}},
		{"feedback query", "/feedback", "portal_proposals", []any{true, true, false, true}},
		{"brief audit", "", "portal_operator_audit", []any{true, true, true, false}},
		{"feedback audit", "/feedback", "portal_operator_audit", []any{true, true, true, false}},
	} {
		t.Run(step.name, func(t *testing.T) {
			b := proposalFixture(t)
			subject := customeridentity.DexSubject(fixtureAgentAudience, "")
			policy, err := json.Marshal([]agentSubject{{
				Issuer: b.f.issuer, Subject: subject, Grants: []string{agentOfferDraftRead, agentOfferFeedback}, OfferRequests: []string{proposalRequestID},
			}})
			if err != nil || b.svc.LinkAgents(t.Context(), fixtureAgentAudience, string(policy)) != nil {
				t.Fatal("could not grant draft reading to the fixture agent")
			}
			path := operatorAPIRoot + "/offer-drafts/" + proposalRequestID + step.suffix
			bearer := fixtureAgentToken(t, b, subject)
			if status, _, _ := agentRequest(t, b, b.site.Client(), http.MethodGet, path, bearer); status != http.StatusOK {
				t.Fatalf("the agent could not read before the gate changed: %d", status)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			owner := migrationDB(t)
			tx, relation := lockFixtureRead(ctx, t, owner, step.table)
			request, err := http.NewRequestWithContext(ctx, http.MethodGet, b.site.URL+path, nil)
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Authorization", "Bearer "+bearer)
			result := startFixtureAgentCall(b, request)
			waitForFixtureDatabaseLock(ctx, t, owner,
				`SELECT EXISTS (SELECT 1 FROM pg_locks WHERE relation=$1 AND NOT granted)`, relation)
			proposalFlags(t, b, step.flags...)
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			response := <-result
			if response.err != nil {
				t.Fatal(response.err)
			}
			body, err := io.ReadAll(response.response.Body)
			if closeErr := response.response.Body.Close(); closeErr != nil {
				t.Error(closeErr)
			}
			if err != nil || response.response.StatusCode != http.StatusServiceUnavailable || strings.Contains(string(body), "startingOffer") {
				t.Fatalf("agent received a private read after a capability closed: %d, %v", response.response.StatusCode, err)
			}
		})
	}
}

type fixtureAgentResult struct {
	response *http.Response
	err      error
}

func startFixtureAgentCall(b *browserFixture, request *http.Request) <-chan fixtureAgentResult {
	result := make(chan fixtureAgentResult, 1)
	go func() {
		response, err := b.site.Client().Do(request)
		result <- fixtureAgentResult{response, err}
	}()
	return result
}

func TestAgentDraftSaveRechecksProposalGateAfterWaiting(t *testing.T) {
	for _, wait := range []string{"request lock", "draft insert"} {
		t.Run(wait, func(t *testing.T) {
			b := proposalFixture(t)
			subject := customeridentity.DexSubject(fixtureAgentAudience, "")
			policy, err := json.Marshal([]agentSubject{{
				Issuer: b.f.issuer, Subject: subject, Grants: []string{"offers.draft.read", "offers.draft.save"}, OfferRequests: []string{proposalRequestID},
			}})
			if err != nil || b.svc.LinkAgents(t.Context(), fixtureAgentAudience, string(policy)) != nil {
				t.Fatal("could not grant the fixture agent access")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			migrator := migrationDB(t)
			lockClass := 1869820518
			lockObject := proposalRequestID
			if wait == "draft insert" {
				lockClass = 19472231
				lockObject = "agent-draft-insert"
				if _, err := migrator.Exec(ctx, `CREATE FUNCTION portal_fixture_wait_for_draft() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN PERFORM pg_advisory_xact_lock(19472231,hashtext('agent-draft-insert')); RETURN NEW; END; $$;
 CREATE TRIGGER portal_fixture_draft_wait BEFORE INSERT ON portal_agent_offer_drafts
 FOR EACH ROW EXECUTE FUNCTION portal_fixture_wait_for_draft()`); err != nil {
					t.Fatal(err)
				}
				cleanupFixtureDDL(t, migrator, "DROP TRIGGER portal_fixture_draft_wait ON portal_agent_offer_drafts; DROP FUNCTION portal_fixture_wait_for_draft()")
			}
			held := beginFixtureTransaction(ctx, t, migrator)
			if _, err := held.Exec(ctx, "SELECT pg_advisory_xact_lock($1,hashtext($2))", lockClass, lockObject); err != nil {
				t.Fatal(err)
			}
			input, err := json.Marshal(map[string]any{
				"key": secret(), "revision": 0, "scope": "A booking website", "deliverables": "A booking page",
				"oneTimeMinor": 1500000, "monthlyMinor": 0, "oneTimeTerms": "One scoped implementation", "monthlyTerms": "",
			})
			if err != nil {
				t.Fatal(err)
			}
			request, err := http.NewRequestWithContext(ctx, http.MethodPost, b.site.URL+operatorAPIRoot+"/offer-drafts/"+proposalRequestID, strings.NewReader(string(input)))
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Authorization", "Bearer "+fixtureAgentToken(t, b, subject))
			result := startFixtureAgentCall(b, request)
			waitForFixtureDatabaseLock(ctx, t, migrator, `SELECT EXISTS (SELECT 1 FROM pg_locks WHERE locktype='advisory'
 AND database=(SELECT oid FROM pg_database WHERE datname=current_database()) AND classid=$1::integer::oid
 AND objid=hashtext($2)::oid AND objsubid=2 AND NOT granted)`, lockClass, lockObject)
			proposalFlags(t, b, true, true, true, false)
			if err := held.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			resultAfter := <-result
			if resultAfter.err != nil {
				t.Fatal(resultAfter.err)
			}
			if err := resultAfter.response.Body.Close(); err != nil {
				t.Fatal(err)
			}
			var count int
			if err := b.pool.QueryRow(ctx, "SELECT count(*) FROM portal_agent_offer_drafts").Scan(&count); err != nil ||
				resultAfter.response.StatusCode != http.StatusServiceUnavailable || count != 0 {
				t.Fatalf("a closed proposal gate admitted the draft: status=%d count=%d err=%v", resultAfter.response.StatusCode, count, err)
			}
		})
	}
}

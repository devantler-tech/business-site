package identity

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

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

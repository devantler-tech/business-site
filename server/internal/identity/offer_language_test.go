package identity

// cspell:words skrev

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
)

// The starting offer is written in the customer's language, whatever language the
// operator reads the page in (#1715).
func TestStartingOfferIsWrittenInTheCustomersLanguage(t *testing.T) {
	b := proposalFixture(t)
	scope := regexp.MustCompile(`(?s)<textarea[^>]*name="scope"[^>]*>([^<]+)</textarea>`)
	start := map[string]string{"da": "En webapp: ", "en": "A web app: "}
	hint := map[string]map[string]string{
		"da": {"da": "Kunden skrev på dansk.", "en": "Kunden skrev på engelsk."},
		"en": {"da": "The client wrote in Danish.", "en": "The client wrote in English."},
	}
	for _, customer := range []string{"da", "en", ""} {
		if _, err := migrationDB(t).Exec(t.Context(), `UPDATE portal_requests SET language=NULLIF($2,'') WHERE id=$1`, proposalRequestID, customer); err != nil {
			t.Fatal(err)
		}
		for _, page := range []string{"da", "en"} {
			want := customer
			if want == "" {
				want = page // An earlier request has no recorded language.
			}
			status, body, _ := b.request(http.MethodGet, "/portal/operator/requests/"+proposalRequestID+"?lang="+page, nil, "")
			field := scope.FindStringSubmatch(body)
			if status != http.StatusOK || len(field) != 2 || !strings.HasPrefix(strings.TrimSpace(field[1]), start[want]) {
				t.Fatalf("customer %q, page %s: the starting offer is not in %s: %d", customer, page, want, status)
			}
			for _, lang := range []string{"da", "en"} {
				if strings.Contains(body, hint[page][lang]) != (lang == customer) {
					t.Fatalf("customer %q, page %s: wrong note about the customer's language", customer, page)
				}
			}
		}
	}
}

// An agent that prepares an offer is told the customer's language and starts from it.
func TestAgentOfferBriefUsesTheCustomersLanguage(t *testing.T) {
	b := proposalFixture(t)
	sharingFlags(t, b, true, true, true, true, true)
	subject := customeridentity.DexSubject(fixtureAgentAudience, "")
	if err := b.svc.LinkAgents(t.Context(), fixtureAgentAudience,
		`[{"issuer":"`+b.f.issuer+`","subject":"`+subject+`","grants":["offers.draft.read"],"offer_requests":["`+proposalRequestID+`"]}]`); err != nil {
		t.Fatal(err)
	}
	bearer := fixtureAgentToken(t, b, subject)
	for customer, want := range map[string]string{"da": `"scope":"En webapp: `, "en": `"scope":"A web app: `} {
		if _, err := migrationDB(t).Exec(t.Context(), `UPDATE portal_requests SET language=$2 WHERE id=$1`, proposalRequestID, customer); err != nil {
			t.Fatal(err)
		}
		status, body, _ := agentRequest(t, b, b.site.Client(), http.MethodGet, operatorAPIRoot+"/offer-drafts/"+proposalRequestID, bearer)
		if status != http.StatusOK || !strings.Contains(body, want) || !strings.Contains(body, `"language":"`+customer+`"`) {
			t.Fatalf("the brief for a customer who wrote in %s does not use that language: %d", customer, status)
		}
	}
}

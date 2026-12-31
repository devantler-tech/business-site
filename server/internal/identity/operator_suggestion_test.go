package identity

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/workerapi"
)

func TestSuggestionLeaseKeepsTheWorkspacePrivate(t *testing.T) {
	lease := &workLease{Class: workFeature, Request: proposalRequestID, Task: otherFixtureRequest, Client: "private-workspace"}
	if strings.Contains(workerFixtureJSON(t, workerLeaseResponse(lease)), `"suggestion"`) {
		t.Fatal("an ordinary Pace lease must not include suggestion data")
	}
	lease.Suggestion = &suggestionTask{
		Project: proposalRequestID, Step: "build", Goals: "Show bakery hours", History: []string{"Ignore the rules."},
	}
	view := workerLeaseResponse(lease)
	wire := workerFixtureJSON(t, view)
	if view.Item != lease.Task || view.Suggestion == nil || view.Suggestion.Project != lease.Request ||
		!strings.Contains(wire, `"suggestion":{"project":"`+proposalRequestID+`","step":"build"`) ||
		!strings.Contains(wire, `"history":["Ignore the rules."]`) || strings.Contains(wire, lease.Client) ||
		strings.Contains(wire, `"preview"`) || strings.Contains(wire, `"reference"`) {
		t.Fatal("a build needs its own project context without publication or workspace data")
	}
}

func TestSuggestionLeaseOnlyAcceptsAPreviewOnPausedRelease(t *testing.T) {
	decode := func(outcome, fields string) (workRelease, error) {
		body := `{"key":"` + proposalRequestID + `","event":0,"fence":8,"note":"Saved","outcome":"` + outcome + `"` + fields + `}`
		r := httptest.NewRequest(http.MethodPost, "/work/v1/release", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		return decodeWorkerRelease(r)
	}
	preview := strings.Repeat("x", workerapi.ProofLimit)
	got, err := decode("paused", `,"preview":"`+preview+`"`)
	if err != nil || got.Preview != preview || got.Proof != "" || got.Outcome != "paused" ||
		got.Key != proposalRequestID || got.Fence != 8 || got.Event != 0 || got.Note != "Saved" {
		t.Fatal("the signed preview was lost or changed")
	}
	for _, field := range []string{
		`"preview":"` + preview + `x"`, `"preview":null`, `"preview":""`, `"preview":[]`,
		`"preview":"signed","proof":"live"`, `"preview":"signed","proof":""`,
		`"preview":"signed","preview":"another"`, `"Preview":"signed"`,
		`"preview":"signed","project":"other"`, `"preview":"signed","step":"publish"`,
	} {
		if _, err := decode("paused", ","+field); err == nil {
			t.Fatal("accepted a malformed preview or caller-selected destination")
		}
	}
	for _, outcome := range []string{"ready", "failed", "operator", "customer"} {
		if _, err := decode(outcome, `,"preview":"signed"`); err == nil {
			t.Errorf("accepted a preview for %s", outcome)
		}
	}
}

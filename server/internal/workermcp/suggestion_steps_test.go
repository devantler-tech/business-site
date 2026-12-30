package workermcp

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/workerapi"
)

func TestWorkerMCPSuggestionPublicationFields(t *testing.T) {
	const repository = "fictional/fixture"
	const base = "https://github.com/" + repository + "/pull/"
	api := workerAPI{options: Options{Suggestions: true, WorkProof: true}}
	task := workerapi.SuggestionTask{Project: fixtureWorkerKey}
	lease := workerapi.Lease{Class: "pace", Repository: repository, Suggestion: &task}
	for _, tc := range []struct {
		step, preview, reference string
		valid                    bool
	}{
		{"build", "", "", true},
		{"build", "receipt", "", false},
		{"build", "", base + "5", false},
		{"publish", "receipt", base + "5", true},
		{"publish", "receipt", base, false},
		{"publish", "receipt", "5", false},
		{"publish", "receipt", base + "0", false},
		{"publish", "receipt", base + "01", false},
		{"publish", "receipt", base + "12345678901", false},
		{"publish", "receipt", base + "5?next=6", false},
	} {
		task.Step, task.Preview, task.Reference = tc.step, tc.preview, tc.reference
		if api.acceptsSuggestion(&lease) != tc.valid {
			t.Fatalf("unexpected admission for %+v", tc)
		}
	}
}

func TestWorkerMCPPreviewStillRequiresValidRelease(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("an invalid preview release reached the worker API")
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(upstream.Close)
	session := workerOptionSession(t, upstream, Options{WorkProof: true, Suggestions: true})
	for field, invalid := range map[string]any{"key": "other", "fence": 0, "event": -1, "note": ""} {
		input := map[string]any{"key": fixtureWorkerKey, "fence": 1, "event": 0, "note": fixtureWorkerNote, "preview": "receipt", "outcome": "paused"}
		input[field] = invalid
		if !callWorkerMCPTest(t, session, "work_release", input).IsError {
			t.Fatalf("the adapter ignored an invalid %s", field)
		}
	}
}

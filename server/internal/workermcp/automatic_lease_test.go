package workermcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/workerapi"
)

func TestWorkerMCPAutomaticOnlyOnPublish(t *testing.T) {
	api := workerAPI{options: Options{WorkProof: true, Suggestions: true}}
	var lease workerapi.Lease
	const build = `{"class":"pace","repository":"fictional/fixture","suggestion":{"project":"` + fixtureWorkerKey + `","step":"build","automatic":true}}`
	if err := json.Unmarshal([]byte(build), &lease); err != nil || lease.Suggestion == nil ||
		!lease.Suggestion.Automatic || api.acceptsSuggestion(&lease) {
		t.Fatal("automatic publishing authority on a build lease must be refused")
	}
	task := lease.Suggestion
	task.Step, task.Preview, task.Reference = "publish", "receipt", "https://github.com/fictional/fixture/pull/42"
	if !api.acceptsSuggestion(&lease) {
		t.Fatal("a complete publishing lease was refused")
	}
	for _, auto := range []bool{false, true} {
		task.Automatic = auto
		body, err := json.Marshal(lease)
		if err != nil || strings.Contains(string(body), `"automatic":`) != auto {
			t.Fatal("automatic publishing status must appear only when granted")
		}
	}
}

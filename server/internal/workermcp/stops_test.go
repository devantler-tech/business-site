package workermcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWorkerMCPForwardsOnlySupportedStops(t *testing.T) {
	got := make(chan string, 1)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var stop releaseInput
		if r.Method != "POST" || r.URL.Path != fixtureWorkerPath+"release" || json.NewDecoder(r.Body).Decode(&stop) != nil {
			t.Error("stop did not use the release API")
		}
		got <- stop.Outcome
		_, _ = w.Write([]byte("null"))
	}))
	t.Cleanup(server.Close)
	session := connectWorkerMCPTest(t, server, fixtureWorkerBearer)
	stop := func(reason string) bool {
		result := callWorkerMCPTest(t, session, "work_release", map[string]any{
			"fence": 1, "event": 0, "key": fixtureWorkerKey, "note": fixtureWorkerNote, "outcome": reason,
		})
		return result.IsError
	}
	for _, reason := range []string{"unsupported", "technology", "money", "legal", "security", "irreversible", "doubt", "customer", "hosting-price", "failed"} {
		if stop(reason) || <-got != reason {
			t.Fatalf("stop %q did not reach the portal unchanged", reason)
		}
	}
	for _, reason := range []string{"resume", "approve", "security,money"} {
		if !stop(reason) || len(got) != 0 {
			t.Fatalf("forwarded invalid reason %q", reason)
		}
	}
}

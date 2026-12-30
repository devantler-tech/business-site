package workermcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestWorkerMCPProofRequiresExplicitOptionAndReady(t *testing.T) {
	var sent atomic.Int32
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent.Add(1)
		var submission releaseWithProof
		if r.Method != http.MethodPost || r.RequestURI != fixtureWorkerPath+"release" ||
			json.NewDecoder(r.Body).Decode(&submission) != nil || submission.Proof != "signed.receipt" ||
			submission.Key != fixtureWorkerKey || submission.Outcome != "ready" || submission.Fence != 1 {
			t.Error("release lost or changed its signed receipt")
		}
		if err := json.NewEncoder(w).Encode(nil); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(upstream.Close)
	for _, on := range []bool{false, true} {
		session := workerOptionSession(t, upstream, Options{WorkProof: on})
		send := func(outcome, proof string) bool {
			result := callWorkerMCPTest(t, session, "work_release", map[string]any{
				"key": fixtureWorkerKey, "fence": 1, "event": 0, "outcome": outcome, "note": fixtureWorkerNote,
				"proof": proof, "reference": "https://github.com/fictional/bakery/pull/42",
			})
			return !result.IsError
		}
		if send("paused", "signed.receipt") || send("ready", strings.Repeat("x", 6145)) ||
			send("ready", "signed.receipt") != on {
			t.Errorf("unexpected proof admission with option %t", on)
		}
	}
	if sent.Load() != 1 {
		t.Fatalf("got %d upstream calls, want one", sent.Load())
	}
}

func TestWorkerMCPAllReviewOutcomesWithOrWithoutProofSupport(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var submission releaseInput
		if json.NewDecoder(r.Body).Decode(&submission) != nil || submission.Outcome != submission.Note {
			t.Error("lost outcome")
		}
		_, _ = w.Write([]byte("null"))
	}))
	t.Cleanup(upstream.Close)
	for _, enabled := range []bool{false, true} {
		session := workerOptionSession(t, upstream, Options{WorkProof: enabled})
		for _, outcome := range []string{"paused", "failed", "ready", "customer", "operator", "hosting-price", "unsupported", "technology", "money", "legal", "security", "irreversible", "doubt"} {
			result := callWorkerMCPTest(t, session, "work_release", map[string]any{
				"key": fixtureWorkerKey, "fence": 1, "event": 0, "outcome": outcome, "note": outcome,
				"reference": "https://github.com/fictional/bakery/pull/42",
			})
			if result.IsError {
				t.Errorf("lost %s with proof support %t", outcome, enabled)
			}
		}
	}
}

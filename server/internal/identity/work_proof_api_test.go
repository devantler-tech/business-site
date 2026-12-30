package identity

import (
	"net/http"
	"strings"
	"testing"
)

func TestOperatorWorkerReleaseForwardsOnlyReadyProof(t *testing.T) {
	q := workerQueueFixture(t)
	worker := newWorkerPolicyFixture(t, "fictional-author", workerClaimAction, workerReleaseAction)
	if err := q.svc.LinkWorkers(worker.policy(t)); err != nil {
		t.Fatal(err)
	}
	token := worker.token(t, nil)
	actor, err := q.svc.workers.verify(t.Context(), token)
	if err != nil {
		t.Fatal(err)
	}
	q.worker = actor
	lease := q.claims(t, proposalRequestID, "")
	report := deliveryReport(t, q, lease)
	submit := func(outcome, proof string, want int) {
		t.Helper()
		body := workerFixtureJSON(t, map[string]any{
			"fence": report.Fence, "event": report.Event, "key": report.Key,
			"outcome": outcome, "note": report.Note, "reference": report.Reference, "proof": proof,
		})
		result := workerHTTPRequest(t, q, http.MethodPost, "/work/v1/release", token, body, "", want)
		if strings.Contains(result, proof) {
			t.Fatal("response returned a receipt")
		}
	}
	submit("ready", report.Proof, http.StatusConflict)
	setEligibilityFlags(t, q.browserFixture, deliveryFlags())
	submit("paused", report.Proof, http.StatusBadRequest)
	submit("ready", strings.Repeat("x", 6145), http.StatusBadRequest)
	submit("ready", report.Proof, http.StatusOK)
	submit("ready", report.Proof, http.StatusOK)
	submit("ready", report.Proof+"x", http.StatusConflict)
	if _, state, reason := deliveryState(t, q, lease); state != "waiting" || reason != "" {
		t.Fatalf("signed project release is %q (%q)", state, reason)
	}
}

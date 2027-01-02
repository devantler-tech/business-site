package identity

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func workerQueueFixture(t *testing.T) *queueFixture {
	t.Helper()
	q := newQueueFixture(t)
	server := httptest.NewUnstartedServer(nil)
	server.Config.Handler = browserHandler(t, q.svc, "https://"+server.Listener.Addr().String()+"/portal/callback")
	t.Cleanup(server.Close)
	server.StartTLS()
	q.site = server
	return q
}

func workerHTTPRequest(t *testing.T, q *queueFixture, method, path, token, body, cookie string, want int) string {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), method, q.site.URL+operatorAPIRoot+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	if cookie != "" {
		r.AddCookie(&http.Cookie{Name: "__Host-portal_session", Value: cookie})
	}
	res, err := q.site.Client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(res.Body)
	if closeErr := res.Body.Close(); closeErr != nil {
		t.Error(closeErr)
	}
	if err != nil || res.StatusCode != want {
		t.Fatalf("%s %s returned %d, want %d: %s (%v)", method, path, res.StatusCode, want, data, err)
	}
	if res.Header.Get("Cache-Control") != "no-store" || res.Header.Get("Set-Cookie") != "" {
		t.Fatalf("%s %s created a session or exposed a cacheable response", method, path)
	}
	return string(data)
}

func TestOperatorWorkerHTTPFencesAuditAndVisibility(t *testing.T) {
	q := workerQueueFixture(t)
	first := newWorkerPolicyFixture(t, "first", workerClaimAction, workerCurrentAction, workerRenewAction, workerReleaseAction)
	other := newWorkerPolicyFixture(t, "other", workerCurrentAction, workerRenewAction)
	if err := q.svc.LinkWorkers(workerFixtureJSON(t, []workerPolicyEntry{first.entry, other.entry})); err != nil {
		t.Fatal(err)
	}
	firstToken, otherToken := first.token(t, nil), other.token(t, nil)
	claim := workerFixtureJSON(t, map[string]string{"key": secret()})
	restore := pauseOperatorAudit(t)
	workerHTTPRequest(t, q, "POST", "/work/v1/claim", firstToken, claim, "", http.StatusServiceUnavailable)
	restore()
	if got := workerHTTPRequest(t, q, "GET", "/work/v1/current", firstToken, "", "", http.StatusOK); got != "null" {
		t.Fatalf("claim without audit opened a lease: %s", got)
	}

	got := workerHTTPRequest(t, q, "POST", "/work/v1/claim", firstToken, claim, "", http.StatusOK)
	var lease workerLeaseView
	if err := json.Unmarshal([]byte(got), &lease); err != nil || lease.Fence <= 0 ||
		lease.Item != proposalRequestID || lease.Repository != fixtureRepository || lease.CustomerBrief == "" {
		t.Fatalf("claim did not return the eligible lease: %s (%v)", got, err)
	}
	if strings.Contains(got, `"client"`) || strings.Contains(got, `"price"`) {
		t.Fatalf("worker received fields outside the brief: %s", got)
	}
	if gotRetry := workerHTTPRequest(t, q, "POST", "/work/v1/claim", firstToken, claim, "", http.StatusOK); gotRetry != got {
		t.Fatalf("retry changed the claim: %s", gotRetry)
	}
	if gotOther := workerHTTPRequest(t, q, "GET", "/work/v1/current", otherToken, "", "", http.StatusOK); gotOther != "null" {
		t.Fatalf("another worker read this lease: %s", gotOther)
	}

	renew := fmt.Sprintf(`{"fence":%d,"event":%d,"key":%q,"note":"Private update"}`, lease.Fence, lease.Event, secret())
	if denied := workerHTTPRequest(t, q, "POST", "/work/v1/renew", otherToken, renew, "", http.StatusConflict); denied != `{"error":"lost"}` {
		t.Fatalf("another worker reached this lease: %s", denied)
	}
	renewed := workerHTTPRequest(t, q, "POST", "/work/v1/renew", firstToken, renew, "", http.StatusOK)
	var next workerLeaseView
	if err := json.Unmarshal([]byte(renewed), &next); err != nil || next.Fence <= lease.Fence ||
		!slices.Contains(next.Notes, "Private update") {
		t.Fatalf("renewal did not advance the fence and record its note: %s (%v)", renewed, err)
	}
	stale := fmt.Sprintf(`{"fence":%d,"event":%d,"key":%q}`, lease.Fence, lease.Event, secret())
	workerHTTPRequest(t, q, "POST", "/work/v1/renew", firstToken, stale, "", http.StatusConflict)

	release := fmt.Sprintf(`{"fence":%d,"event":%d,"key":%q,"outcome":"paused","note":"Saved progress"}`,
		next.Fence, next.Event, secret())
	for range 2 {
		workerHTTPRequest(t, q, "POST", "/work/v1/release", firstToken, release, "", http.StatusOK)
	}
	if current := workerHTTPRequest(t, q, "GET", "/work/v1/current", firstToken, "", "", http.StatusOK); current != "null" {
		t.Fatalf("release retained a current lease: %s", current)
	}
	audit := q.auditRows()
	for _, line := range []string{"agent work.claim.attempt allowed", "agent work.claim allowed", "agent work.renew refused", "agent work.release allowed"} {
		if !slices.Contains(audit, line) {
			t.Errorf("missing audit result %q", line)
		}
	}
}

func TestOperatorWorkerHTTPRequiresIndependentGateAndGrant(t *testing.T) {
	q := workerQueueFixture(t)
	worker := newWorkerPolicyFixture(t, "claim-only", workerClaimAction)
	token := worker.token(t, nil)
	claim := workerFixtureJSON(t, map[string]string{"key": secret()})
	workerHTTPRequest(t, q, "POST", "/work/v1/claim", token, claim, "", http.StatusUnauthorized)
	if err := q.svc.LinkWorkers(worker.policy(t)); err != nil {
		t.Fatal(err)
	}
	agent := linkFixtureAgent(t, q.browserFixture, nil)
	workerHTTPRequest(t, q, "POST", "/work/v1/claim", fixtureAgentToken(t, q.browserFixture, agent), claim, "", http.StatusUnauthorized)
	workerHTTPRequest(t, q, "POST", "/work/v1/claim", token, claim, "ambiguous", http.StatusUnauthorized)
	workerHTTPRequest(t, q, "GET", "/audit", token, "", "", http.StatusUnauthorized)
	workerHTTPRequest(t, q, "GET", "/work/v1/current", token, "", "", http.StatusForbidden)
	workerHTTPRequest(t, q, "POST", "/work/v1/claim?client=other", token, claim, "", http.StatusBadRequest)
	forged := workerFixtureJSON(t, map[string]string{"key": secret(), "client": "other", "approval": "invented"})
	workerHTTPRequest(t, q, "POST", "/work/v1/claim", token, forged, "", http.StatusBadRequest)
	flags := queueFlags()
	delete(flags, "portal-work-queue")
	setEligibilityFlags(t, q.browserFixture, flags)
	workerHTTPRequest(t, q, "POST", "/work/v1/claim", token, claim, "", http.StatusServiceUnavailable)
	setEligibilityFlags(t, q.browserFixture, queueFlags())
	workerHTTPRequest(t, q, "POST", "/work/v1/claim", token, claim, "", http.StatusOK)
}

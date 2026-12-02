package zitadel

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"sync/atomic"
	"testing"
)

const guardFixtureTarget = "fixture-grant-target"
const guardFixtureEndpoint = "http://guard.example.test/check"

func TestGuardRegistrationRequiresExactTargetAndCompleteRequestCoverage(t *testing.T) {
	for _, variant := range []string{"exact", "wrong endpoint", "wrong key", "wrong target", "wrong payload", "continues on error",
		"wrong target type", "target unavailable", "target changed during read", "executions unavailable", "incomplete inventory", "missing route", "duplicate route",
		"response route", "service route", "unknown route", "multiple targets"} {
		t.Run(variant, func(t *testing.T) {
			reader := directoryFixture(t, guardRegistrationFixture(t, variant))
			guard, err := NewGrantGuard(reader, "fixture-instance", guardFixtureKey)
			if err != nil {
				t.Fatal(err)
			}
			err = guard.VerifyRegistration(t.Context(), guardFixtureTarget, guardFixtureEndpoint)
			if variant == "exact" && err != nil || variant != "exact" && !errors.Is(err, ErrUnavailable) {
				t.Fatalf("verification returned %v", err)
			}
		})
	}
}

func guardRegistrationFixture(t *testing.T, variant string) http.HandlerFunc {
	t.Helper()
	var targetReads atomic.Int32
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /v2/actions/targets/" + guardFixtureTarget:
			if variant == "target unavailable" {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			targetVariant := variant
			if targetReads.Add(1) > 1 && variant == "target changed during read" {
				targetVariant = "continues on error"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"target": guardTargetFixture(targetVariant)})
		case "POST /v2/actions/executions/search":
			serveGuardExecutions(t, w, r, variant)
		default:
			t.Errorf("unexpected provider operation %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}
}

func guardTargetFixture(variant string) map[string]any {
	target := map[string]any{
		"id": guardFixtureTarget, "endpoint": guardFixtureEndpoint, "signingKey": guardFixtureKey,
		"payloadType": "PAYLOAD_TYPE_JSON", "restWebhook": map[string]bool{"interruptOnError": true},
	}
	switch variant {
	case "wrong endpoint":
		target["endpoint"] = "https://unrelated.example.test/check"
	case "wrong key":
		target["signingKey"] = "other-fictional-key"
	case "wrong target":
		target["id"] = "unknown-target"
	case "wrong payload":
		target["payloadType"] = "PAYLOAD_TYPE_JWT"
	case "continues on error":
		target["restWebhook"] = map[string]bool{"interruptOnError": false}
	case "wrong target type":
		delete(target, "restWebhook")
		target["restCall"] = map[string]bool{"interruptOnError": true}
	}
	return target
}

func serveGuardExecutions(t *testing.T, w http.ResponseWriter, r *http.Request, variant string) {
	t.Helper()
	if variant == "executions unavailable" {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	var q struct {
		Pagination struct{ Limit string } `json:"pagination"`
		Filters    []struct {
			Target struct {
				ID string `json:"targetId"`
			} `json:"targetFilter"`
		} `json:"filters"`
	}
	if json.NewDecoder(r.Body).Decode(&q) != nil || q.Pagination.Limit != strconv.Itoa(len(guardedIdentityMethods)+1) ||
		len(q.Filters) != 1 || q.Filters[0].Target.ID != guardFixtureTarget {
		t.Error("the execution read did not bound and filter the exact target")
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	// Give every method its own exact request execution, including the bulk refusal.
	executions := make([]map[string]any, 0, len(guardedIdentityMethods))
	for method := range guardedIdentityMethods {
		executions = append(executions, guardExecutionFixture("request", "method", method, guardFixtureTarget))
	}
	total := len(executions)
	switch variant {
	case "incomplete inventory":
		total++
	case "missing route":
		executions = executions[:len(executions)-1]
		total--
	case "duplicate route":
		executions[0] = executions[1]
	case "response route":
		executions[0] = guardExecutionFixture("response", "method", managementService+"AddOrgMember", guardFixtureTarget)
	case "service route":
		executions[0] = guardExecutionFixture("request", "service", "zitadel.management.v1.ManagementService", guardFixtureTarget)
	case "unknown route":
		executions[0] = guardExecutionFixture("request", "method", managementService+"Missing", guardFixtureTarget)
	case "multiple targets":
		executions[0]["targets"] = []string{guardFixtureTarget, "unrelated-target"}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"pagination": map[string]string{"totalResult": strconv.Itoa(total)}, "executions": executions,
	})
}

func guardExecutionFixture(kind, key, method, target string) map[string]any {
	return map[string]any{
		"condition": map[string]any{kind: map[string]string{key: method}},
		"targets":   []string{target},
	}
}

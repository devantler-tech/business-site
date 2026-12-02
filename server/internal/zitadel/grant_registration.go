package zitadel

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// VerifyRegistration reads the native guard target and every request execution
// registered for it. It neither configures actions nor authorizes deletion.
func (g *GrantGuard) VerifyRegistration(ctx context.Context, targetID, endpoint string) error {
	parsed, err := url.Parse(endpoint)
	if g == nil || g.reader == nil || !identifier.MatchString(targetID) || err != nil || parsed.Hostname() == "" ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Path != "/check" ||
		parsed.RawPath != "" || parsed.User != nil || parsed.ForceQuery || parsed.RawQuery != "" || parsed.Fragment != "" {
		return ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// Retake the target after inventory so a change during verification refuses.
	if !g.matchesNativeTarget(ctx, targetID, endpoint) || !g.hasNativeRequestCoverage(ctx, targetID) || !g.matchesNativeTarget(ctx, targetID, endpoint) {
		return ErrUnavailable
	}
	return nil
}

func (g *GrantGuard) matchesNativeTarget(ctx context.Context, targetID, endpoint string) bool {
	var response struct {
		Target struct {
			ID          string `json:"id"`
			Endpoint    string `json:"endpoint"`
			SigningKey  string `json:"signingKey"`
			PayloadType string `json:"payloadType"`
			Webhook     *struct {
				Interrupt bool `json:"interruptOnError"`
			} `json:"restWebhook"`
			Call  json.RawMessage `json:"restCall"`
			Async json.RawMessage `json:"restAsync"`
		} `json:"target"`
	}
	if _, err := g.reader.call(ctx, http.MethodGet, "/v2/actions/targets/"+targetID, nil, &response, nil); err != nil {
		return false
	}
	t := response.Target
	return t.ID == targetID && t.Endpoint == endpoint && t.Webhook != nil && t.Webhook.Interrupt &&
		t.Call == nil && t.Async == nil && hmac.Equal([]byte(t.SigningKey), []byte(g.key)) &&
		(t.PayloadType == "PAYLOAD_TYPE_JSON" || t.PayloadType == "PAYLOAD_TYPE_UNSPECIFIED" || t.PayloadType == "")
}

func (g *GrantGuard) hasNativeRequestCoverage(ctx context.Context, targetID string) bool {
	want := len(guardedIdentityMethods)
	query := map[string]any{
		"pagination": map[string]string{"limit": strconv.Itoa(want + 1)},
		"filters":    []any{map[string]any{"targetFilter": map[string]string{"targetId": targetID}}},
	}
	var response struct {
		Pagination struct {
			Total uint64 `json:"totalResult,string"`
		} `json:"pagination"`
		Executions []struct {
			Condition struct {
				Request struct {
					Method  string `json:"method"`
					Service string `json:"service"`
					All     bool   `json:"all"`
				} `json:"request"`
			} `json:"condition"`
			Targets []string `json:"targets"`
		} `json:"executions"`
	}
	if _, err := g.reader.call(ctx, http.MethodPost, "/v2/actions/executions/search", query, &response, nil); err != nil ||
		response.Pagination.Total != uint64(want) || len(response.Executions) != want {
		return false
	}
	seen := make(map[string]bool, want)
	for _, execution := range response.Executions {
		request := execution.Condition.Request
		if _, ok := guardedIdentityMethods[request.Method]; !ok || seen[request.Method] || request.Service != "" || request.All ||
			len(execution.Targets) != 1 || execution.Targets[0] != targetID {
			return false
		}
		seen[request.Method] = true
	}
	return true
}

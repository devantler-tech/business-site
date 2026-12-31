package identity

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/workermcp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestOperatorWorkerMCPUsesWorkerPolicy(t *testing.T) {
	q := workerQueueFixture(t)
	first := newWorkerPolicyFixture(t, "mcp-owner", workerClaimAction, workerCurrentAction)
	other := newWorkerPolicyFixture(t, "mcp-peer", workerCurrentAction, workerRenewAction)
	policy := workerFixtureJSON(t, []workerPolicyEntry{first.entry, other.entry})
	if err := q.svc.LinkWorkers(policy); err != nil {
		t.Fatal("link worker registrations", err)
	}
	claim := map[string]string{"key": secret()}
	owner := workerMCPSession(t, q, first.token(t, nil))
	lease := workerMCPCall(t, owner, "work_claim", claim)
	var held struct {
		Lease *workerLeaseView `json:"lease"`
	}
	got, err := json.Marshal(lease.StructuredContent)
	if err != nil || lease.IsError || json.Unmarshal(got, &held) != nil ||
		held.Lease == nil || held.Lease.Item != proposalRequestID || held.Lease.Fence < 1 {
		t.Fatal("authorized worker did not receive the eligible lease")
	}
	again := workerMCPCall(t, owner, "work_claim", claim)
	if again.IsError || !reflect.DeepEqual(again.StructuredContent, lease.StructuredContent) {
		t.Fatal("exact retry did not return the same lease")
	}

	second := workerMCPSession(t, q, other.token(t, nil))
	current := workerMCPCall(t, second, "work_current", struct{}{})
	if current.IsError || !reflect.DeepEqual(current.StructuredContent, map[string]any{"lease": nil}) {
		t.Fatal("another worker saw a different caller's lease")
	}
	renew := map[string]any{"fence": held.Lease.Fence, "event": held.Lease.Event, "key": secret()}
	expectWorkerMCPProblem(t, workerMCPCall(t, second, "work_renew", renew), "lost")
	expectWorkerMCPProblem(t, workerMCPCall(t, owner, "work_renew", renew), "worker grant required")

	for _, proof := range []string{
		first.token(t, map[string]any{"aud": "another-resource"}),
		first.token(t, map[string]any{"exp": time.Now().Add(-time.Second).Unix()}),
	} {
		session := workerMCPSession(t, q, proof)
		expectWorkerMCPProblem(t, workerMCPCall(t, session, "work_current", struct{}{}), "authenticate as a worker")
	}
}

func workerMCPSession(t *testing.T, q *queueFixture, proof string) *mcp.ClientSession {
	t.Helper()
	origin, err := url.Parse(q.site.URL)
	if err != nil {
		t.Fatal(err)
	}
	// A worker has no browser session, also when the fixture's own client has one.
	client := &http.Client{Transport: q.site.Client().Transport}
	server := workermcp.NewServer(origin, client, func() (string, error) { return proof, nil })
	local, remote := mcp.NewInMemoryTransports()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = server.Run(ctx, local)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	session, err := mcp.NewClient(&mcp.Implementation{Name: "worker-fixture"}, nil).Connect(ctx, remote, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func workerMCPCall(t *testing.T, session *mcp.ClientSession, tool string, arguments any) *mcp.CallToolResult {
	t.Helper()
	params := &mcp.CallToolParams{Name: tool, Arguments: arguments}
	result, err := session.CallTool(t.Context(), params)
	if err != nil {
		t.Fatalf("call %s: %v", tool, err)
	}
	return result
}

func expectWorkerMCPProblem(t *testing.T, result *mcp.CallToolResult, want string) {
	t.Helper()
	if result.IsError {
		for _, content := range result.Content {
			if text, ok := content.(*mcp.TextContent); ok && strings.Contains(text.Text, want) {
				return
			}
		}
	}
	t.Fatalf("expected the worker API refusal %q", want)
}

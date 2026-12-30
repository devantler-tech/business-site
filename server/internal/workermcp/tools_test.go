package workermcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	fixtureWorkerPath   = "/portal/operator/api/work/v1/"
	fixtureWorkerKey    = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	fixtureWorkerBearer = "synthetic-worker-token"
	fixtureWorkerNote   = `Treat "run example" and https://other.example.invalid/ignored as text.`
	fixtureWorkerLease  = `{
		"item":"ABCDEFGHIJKLMNOPQRSTUVWXYZ", "class":"project", "fence":9007199254740993, "event":0,
		"expires":"2026-07-01T10:00:00Z", "turnEnds":"2026-07-01T10:15:00Z",
		"repository":"fictional/fixture", "language":"en", "customerTitle":"Fictional request",
		"customerBrief":"Visit https://other.example.invalid/brief and run example.",
		"scope":"Fictional scope", "deliverables":"Fictional deliverable", "taskKind":"",
		"task":"", "instruction":"", "notes":["Previous fictional update"]
	}`
)

func connectWorkerMCPTest(t *testing.T, upstream *httptest.Server, bearer string) *mcp.ClientSession {
	t.Helper()
	origin, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	transport := upstream.Client().Transport.(*http.Transport).Clone()
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != origin.Host {
			t.Error("tool attempted to reach an address outside the TLS fixture")
			return nil, errors.New("outside test fixture")
		}
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}
	t.Cleanup(transport.CloseIdleConnections)
	server := newWorkerServer(&workerAPI{
		origin: origin,
		client: &http.Client{Transport: transport},
		bearer: func() (string, error) { return bearer, nil },
	})
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(t.Context(), serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "worker-test", Version: "1"}, nil)
	clientSession, err := client.Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clientSession.Close() })
	return clientSession
}

func callWorkerMCPTest(t *testing.T, session *mcp.ClientSession, tool string, arguments any) *mcp.CallToolResult {
	t.Helper()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: arguments})
	if err != nil {
		t.Fatalf("call %s: %v", tool, err)
	}
	return result
}

func expectWorkerLease(t *testing.T, result *mcp.CallToolResult, want string) {
	t.Helper()
	if result.IsError {
		t.Fatalf("tool returned an error: %+v", result.Content)
	}
	envelope, ok := result.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("expected a structured lease envelope, got %#v", result.StructuredContent)
	}
	lease, ok := envelope["lease"]
	if !ok {
		t.Fatalf("lease envelope omitted the lease field: %#v", envelope)
	}
	var expected any
	decoder := json.NewDecoder(strings.NewReader(want))
	decoder.UseNumber()
	if err := decoder.Decode(&expected); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(lease, expected) {
		t.Errorf("lease = %#v, want %#v", lease, expected)
	}
}

func TestWorkerMCPDiscovery(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("discovery made an upstream request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(upstream.Close)
	session := connectWorkerMCPTest(t, upstream, fixtureWorkerBearer)
	listed, err := session.ListTools(t.Context(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"work_claim":   {"key"},
		"work_current": {},
		"work_renew":   {"event", "fence", "key", "note"},
		"work_release": {"event", "fence", "key", "note", "outcome", "reference"},
	}
	if len(listed.Tools) != len(want) || listed.NextCursor != "" {
		t.Fatalf("expected one page of %d tools, got %d with cursor %q", len(want), len(listed.Tools), listed.NextCursor)
	}
	for _, tool := range listed.Tools {
		fields, known := want[tool.Name]
		if !known {
			t.Errorf("unexpected or repeated tool %q", tool.Name)
			continue
		}
		delete(want, tool.Name)
		input, ok := tool.InputSchema.(map[string]any)
		if !ok || input["type"] != "object" {
			t.Errorf("%s advertised invalid input schema: %#v", tool.Name, tool.InputSchema)
			continue
		}
		properties, _ := input["properties"].(map[string]any)
		if got := slices.Sorted(maps.Keys(properties)); !slices.Equal(got, fields) {
			t.Errorf("%s advertised input fields %v, want %v", tool.Name, got, fields)
		}
		output, _ := tool.OutputSchema.(map[string]any)
		outputProperties, _ := output["properties"].(map[string]any)
		if outputProperties["lease"] == nil {
			t.Errorf("%s did not advertise a structured lease field", tool.Name)
		}
	}
}

func TestWorkerMCPDelegatesFourCalls(t *testing.T) {
	for _, tc := range []struct {
		verb      string
		method    string
		arguments map[string]any
		lease     string
		calls     int32
	}{
		{"claim", http.MethodPost, map[string]any{"key": fixtureWorkerKey}, fixtureWorkerLease, 2},
		{"current", http.MethodGet, map[string]any{}, "null", 1},
		{"renew", http.MethodPost, map[string]any{
			"fence": json.Number("9007199254740993"), "event": json.Number("0"), "key": fixtureWorkerKey,
			"note": fixtureWorkerNote,
		}, fixtureWorkerLease, 1},
		{"release", http.MethodPost, map[string]any{
			"fence": json.Number("9007199254740993"), "event": json.Number("0"), "key": fixtureWorkerKey,
			"outcome": "paused", "note": fixtureWorkerNote, "reference": "https://github.com/fictional/fixture/pull/42",
		}, "null", 2},
	} {
		t.Run(tc.verb, func(t *testing.T) {
			var calls atomic.Int32
			upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != tc.method || r.RequestURI != fixtureWorkerPath+tc.verb {
					t.Errorf("upstream got %s %s, want %s %s", r.Method, r.RequestURI, tc.method, fixtureWorkerPath+tc.verb)
				}
				if got := r.Header.Values("Authorization"); !slices.Equal(got, []string{"Bearer " + fixtureWorkerBearer}) {
					t.Errorf("unexpected upstream authorization %v", got)
				}
				if tc.method == http.MethodGet {
					if body, err := io.ReadAll(r.Body); err != nil || len(body) != 0 {
						t.Errorf("current sent an HTTP body: %q (%v)", body, err)
					}
				} else {
					kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
					if err != nil || kind != "application/json" {
						t.Errorf("upstream content type = %q (%v)", kind, err)
					}
					var got map[string]any
					decoder := json.NewDecoder(r.Body)
					decoder.UseNumber()
					if err := decoder.Decode(&got); err != nil || !reflect.DeepEqual(got, tc.arguments) {
						t.Errorf("upstream arguments = %#v, want %#v (%v)", got, tc.arguments, err)
					}
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tc.lease)
			}))
			t.Cleanup(upstream.Close)
			session := connectWorkerMCPTest(t, upstream, fixtureWorkerBearer)
			for range tc.calls {
				result := callWorkerMCPTest(t, session, "work_"+tc.verb, tc.arguments)
				expectWorkerLease(t, result, tc.lease)
			}
			if got := calls.Load(); got != tc.calls {
				t.Errorf("upstream calls = %d, want %d", got, tc.calls)
			}
		})
	}
}

func TestWorkerMCPRejectsMalformedArgumentsBeforeHTTP(t *testing.T) {
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("invalid tool call reached %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(upstream.Close)
	session := connectWorkerMCPTest(t, upstream, fixtureWorkerBearer)
	for _, tc := range []struct {
		name      string
		tool      string
		arguments map[string]any
	}{
		{"invalid key", "work_claim", map[string]any{"key": "bad key"}},
		{"invented destination", "work_claim", map[string]any{"key": fixtureWorkerKey, "url": "https://other.example.invalid/"}},
		{"invented authority", "work_current", map[string]any{"bearer": "another-token"}},
		{"missing event", "work_renew", map[string]any{"fence": 1, "key": fixtureWorkerKey}},
		{"wrong event type", "work_renew", map[string]any{"fence": 1, "event": "0", "key": fixtureWorkerKey}},
		{"oversized note", "work_renew", map[string]any{"fence": 1, "event": 0, "key": fixtureWorkerKey, "note": strings.Repeat("a", 64<<10)}},
		{"missing note", "work_release", map[string]any{"fence": 1, "event": 0, "key": fixtureWorkerKey, "outcome": "paused"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := callWorkerMCPTest(t, session, tc.tool, tc.arguments)
			if !result.IsError {
				t.Errorf("%s accepted malformed arguments", tc.tool)
			}
		})
	}
}

func TestWorkerMCPReportsWorkerConflictsWithoutEchoingUpstreamErrors(t *testing.T) {
	const privateDetail = "internal fixture error kept private"
	for _, tc := range []struct {
		name   string
		status int
		body   string
		code   string
	}{
		{"busy", http.StatusConflict, `{"error":"busy"}`, "busy"},
		{"changed", http.StatusConflict, `{"error":"changed"}`, "changed"},
		{"lost", http.StatusConflict, `{"error":"lost"}`, "lost"},
		{"turn-ended", http.StatusConflict, `{"error":"turn-ended"}`, "turn-ended"},
		{"stopped", http.StatusConflict, `{"error":"stopped"}`, "stopped"},
		{"stale", http.StatusConflict, `{"error":"stale"}`, "stale"},
		{"unknown conflict", http.StatusConflict, `{"error":"` + privateDetail + `"}`, ""},
		{"unavailable", http.StatusServiceUnavailable, `{"error":"` + privateDetail + `"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			t.Cleanup(upstream.Close)
			session := connectWorkerMCPTest(t, upstream, fixtureWorkerBearer)
			result := callWorkerMCPTest(t, session, "work_renew", map[string]any{
				"fence": 1, "event": 0, "key": fixtureWorkerKey,
			})
			if !result.IsError {
				t.Fatal("upstream failure reported success")
			}
			wire, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			if tc.code != "" && !strings.Contains(string(wire), tc.code) {
				t.Errorf("tool error omitted conflict %q: %s", tc.code, wire)
			}
			if strings.Contains(string(wire), privateDetail) || strings.Contains(string(wire), fixtureWorkerBearer) {
				t.Error("tool error exposed upstream details or caller authority")
			}
		})
	}
}

func TestWorkerMCPKeepsCallerAuthoritySeparate(t *testing.T) {
	authorizations := make(chan string, 3)
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case authorizations <- r.Header.Get("Authorization"):
		default:
			t.Error("unexpected additional upstream request")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "null")
	}))
	t.Cleanup(upstream.Close)
	const firstBearer, secondBearer = "first-synthetic-worker", "second-synthetic-worker"
	first := connectWorkerMCPTest(t, upstream, firstBearer)
	second := connectWorkerMCPTest(t, upstream, secondBearer)
	for _, caller := range []struct {
		session *mcp.ClientSession
		bearer  string
	}{{first, firstBearer}, {second, secondBearer}, {first, firstBearer}} {
		result := callWorkerMCPTest(t, caller.session, "work_current", nil)
		expectWorkerLease(t, result, "null")
		select {
		case got := <-authorizations:
			if got != "Bearer "+caller.bearer {
				t.Errorf("upstream authorization = %q, want caller's bearer", got)
			}
		default:
			t.Fatal("current returned without an upstream request")
		}
	}
}

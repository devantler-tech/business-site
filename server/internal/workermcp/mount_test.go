package workermcp

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func workerOptionSession(t *testing.T, upstream *httptest.Server, options Options) *mcp.ClientSession {
	t.Helper()
	origin, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	server := NewServerWithOptions(origin, upstream.Client(), func() (string, error) {
		return fixtureWorkerBearer, nil
	}, options)
	local, remote := mcp.NewInMemoryTransports()
	publisher, err := server.Connect(t.Context(), local, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = publisher.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "worker-option-test"}, nil)
	session, err := client.Connect(t.Context(), remote, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// A failed write is never probed again at a different mount.
func TestWorkerMCPUsesOneConfiguredMount(t *testing.T) {
	for _, tc := range []struct {
		root bool
		path string
	}{{true, "/operator/api/work/v1/claim"}, {false, "/portal/operator/api/work/v1/claim"}} {
		var calls atomic.Int32
		upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if r.RequestURI != tc.path || r.Method != http.MethodPost {
				t.Errorf("wrong worker destination %s %s", r.Method, r.RequestURI)
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		t.Cleanup(upstream.Close)
		session := workerOptionSession(t, upstream, Options{AtRoot: tc.root})
		result := callWorkerMCPTest(t, session, "work_claim", map[string]string{"key": fixtureWorkerKey})
		if !result.IsError || calls.Load() != 1 {
			t.Fatalf("unavailable mount received %d calls", calls.Load())
		}
	}
}

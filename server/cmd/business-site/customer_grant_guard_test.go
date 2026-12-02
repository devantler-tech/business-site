package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCustomerGrantGuardCommandUsesItsOwnListener(t *testing.T) {
	configuredPublicArtifact(t)
	projection := filepath.Join(t.TempDir(), "guard.json")
	if err := os.WriteFile(projection, []byte(`{
  "issuer": "https://identity.example.test",
  "customerOrganization": "fixture-customers",
  "instance": "fixture-instance",
  "signingKey": "fictional-signed-grant-guard-test-key",
  "readerToken": "fictional-read-only-token"
}`), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	args := []string{"--customer-grant-guard-projection", projection, "--listen", listener.Addr().String()}
	for _, other := range [][]string{{"--migrate"}, {"--check-public"}, {"--portal-invite"}, {"--identity-materialize"}, {"--customer-grant-guard-projection", projection}} {
		failListen := func(_, _ string) (net.Listener, error) {
			t.Fatal("mixed commands opened a listener")
			return nil, nil
		}
		if err := runWithListen(t.Context(), append(args[:len(args):len(args)], other...), io.Discard, failListen); err == nil || strings.Contains(err.Error(), projection) {
			t.Fatalf("mixed command did not refuse privately: %v", err)
		}
	}
	result := make(chan error, 1)
	go func() {
		result <- runWithListen(ctx, args, io.Discard, func(_, _ string) (net.Listener, error) { return listener, nil })
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-result; err != nil {
			t.Errorf("guard listener failed: %v", err)
		}
	})
	client := &http.Client{Timeout: 2 * time.Second}
	for _, request := range []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, "/healthz", http.StatusNoContent},
		{http.MethodPost, "/check", http.StatusUnauthorized},
		{http.MethodGet, "/check", http.StatusMethodNotAllowed},
		{http.MethodGet, "/portal/", http.StatusNotFound},
		{http.MethodGet, "/", http.StatusNotFound},
	} {
		req, err := http.NewRequestWithContext(t.Context(), request.method, "http://"+listener.Addr().String()+request.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != request.want {
			t.Fatalf("%s %s returned %d, want %d", request.method, request.path, res.StatusCode, request.want)
		}
	}
}

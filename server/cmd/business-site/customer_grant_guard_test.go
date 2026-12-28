package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/runtimeapp"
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
	args := []string{"--customer-grant-guard-projection", projection, "--listen", "127.0.0.1:0"}
	refusedListen := func(_, _ string) (net.Listener, error) {
		t.Fatal("a refused command opened a listener")
		return nil, nil
	}
	for _, other := range [][]string{{"--migrate"}, {"--check-public"}, {"--portal-invite"}, {"--identity-materialize"}, {"--customer-grant-guard-projection", projection}} {
		if err := runWithListen(t.Context(), append(args[:len(args):len(args)], other...), io.Discard, refusedListen); err == nil || strings.Contains(err.Error(), projection) {
			t.Fatalf("mixed command did not refuse privately: %v", err)
		}
	}
	if os.Geteuid() == 0 || os.Getegid() == 0 {
		if err := runWithListen(t.Context(), args, io.Discard, refusedListen); !errors.Is(err, runtimeapp.ErrCustomerGrantGuard) {
			t.Fatalf("privileged process did not refuse before listening: %v", err)
		}
		return
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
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
	client := &http.Client{Timeout: 10 * time.Second}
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

func TestCustomerGrantVerificationRefusesMixedCommandsBeforeStartup(t *testing.T) {
	configuredPublicArtifact(t)
	projection := filepath.Join(t.TempDir(), "guard.json")
	for _, other := range [][]string{nil, {"--listen", "127.0.0.1:0"}, {"--migrate"}, {"--customer-grant-guard-projection", projection}} {
		var output strings.Builder
		args := append([]string{"--verify-customer-grant-guard-projection", projection}, other...)
		err := runWithListen(t.Context(), args, &output, func(_, _ string) (net.Listener, error) {
			t.Fatal("verification started a listener")
			return nil, nil
		})
		if !errors.Is(err, runtimeapp.ErrCustomerGrantGuard) || output.Len() != 0 {
			t.Fatalf("verification returned an unexpected result: %v", err)
		}
	}
}

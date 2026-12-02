package runtimeapp

import (
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestCustomerRestoreProviderRequiresItsProjectedTLSAuthority(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	bad := projectedIdentityFixture(t, []byte("not a certificate"), 0400)
	if _, err := projectedCustomerRestoreProvider(bad); !errors.Is(err, ErrConfig) {
		t.Fatal("a missing restore trust authority did not stop setup")
	}
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	bound := projectedIdentityFixture(t, cert, 0400)
	client, err := projectedCustomerRestoreProvider(bound)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal("the private provider certificate was refused")
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("private provider answered %d", res.StatusCode)
	}
}

func TestCustomerRestoreDatabaseRequiresHeldNamespaceAndVerifiedTLS(t *testing.T) {
	const namespace = "portal-recovery-1234"
	const host = "portal-restore-rw.portal-recovery-1234.svc.cluster.local"
	root := url.QueryEscape("/run/restore/ca.crt")
	fixture := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword("portal_runtime", "fixture-only"),
		Host:     host + ":5432",
		Path:     "/portal",
		RawQuery: "sslmode=verify-full&sslrootcert=" + root,
	}
	valid := fixture.String()
	for _, trial := range []struct{ name, dsn string }{
		{"isolated", valid},
		{"foreign namespace", strings.Replace(valid, namespace, "portal-recovery-9876", 1)},
		{"wrong resource", strings.Replace(valid, "portal-restore-rw", "identity-restore-rw", 1)},
		{"second host", strings.Replace(valid, host, host+",example.invalid", 1)},
		{"foreign database", strings.Replace(valid, "/portal?", "/another?", 1)},
		{"unverified TLS", strings.Replace(valid, "verify-full", "require", 1)},
		{"address override", valid + "&host=example.invalid"},
		{"service override", valid + "&service=local"},
		{"second root", valid + "&sslrootcert=" + url.QueryEscape("/other.crt")},
		{"relative root", strings.Replace(valid, root, "ca.crt", 1)},
	} {
		t.Run(trial.name, func(t *testing.T) {
			if got := validCustomerRestoreDatabase(trial.dsn, namespace); got != (trial.name == "isolated") {
				t.Fatalf("restore connection admitted = %t", got)
			}
		})
	}
}

package runtimeapp

import (
	"net/url"
	"strings"
	"testing"
)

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

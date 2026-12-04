package main

import (
	"bytes"
	"errors"
	"net"
	"path/filepath"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/runtimeapp"
)

func TestCustomerRemovalReplayIsExclusive(t *testing.T) {
	configuredPublicArtifact(t)
	const flag = "--replay-customer-removals-projection"
	filename := filepath.Join(t.TempDir(), "missing-recovery-input")
	neverServe := func(_, _ string) (net.Listener, error) {
		t.Fatal("restore replay started serving")
		return nil, nil
	}
	for _, extra := range [][]string{nil, {"--check-public"}, {"--migrate"}, {flag, filename}} {
		args := append([]string{flag, filename}, extra...)
		var output bytes.Buffer
		if err := runWithListen(t.Context(), args, &output, neverServe); !errors.Is(err, runtimeapp.ErrConfig) || output.Len() != 0 {
			t.Fatalf("restore replay gave an unexpected result without a valid projection: %v", err)
		}
	}
}

package main

import (
	"bytes"
	"errors"
	"net"
	"path/filepath"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/runtimeapp"
)

func TestCustomerRemovalJournalRegistrationIsExclusive(t *testing.T) {
	requireExclusiveJournalProjection(t, "--register-customer-removal-journal-projection")
}

func TestPairedRemovalFixtureRequiresAnExclusivePrivateProjection(t *testing.T) {
	requireExclusiveJournalProjection(t, "--seed-paired-removal-fixture-projection")
}

func requireExclusiveJournalProjection(t *testing.T, flag string) {
	t.Helper()
	configuredPublicArtifact(t)
	projection := filepath.Join(t.TempDir(), "missing-projection")
	refusedListener := func(_, _ string) (net.Listener, error) {
		t.Fatal("journal command opened a listener")
		return nil, nil
	}
	for _, args := range [][]string{
		{flag, projection},
		{flag, projection, "--check-public"},
		{flag, projection, "--migrate"},
		{flag, projection, flag, projection},
		{flag + "="},
	} {
		var output bytes.Buffer
		err := runWithListen(t.Context(), args, &output, refusedListener)
		if !errors.Is(err, runtimeapp.ErrConfig) || output.Len() != 0 {
			t.Fatalf("journal command must refuse invalid configuration without printing it: %v", err)
		}
	}
}

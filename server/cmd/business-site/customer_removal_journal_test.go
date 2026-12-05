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
	configuredPublicArtifact(t)
	projection := filepath.Join(t.TempDir(), "missing-journal")
	refusedListener := func(_, _ string) (net.Listener, error) {
		t.Fatal("journal registration opened a listener")
		return nil, nil
	}
	for _, args := range [][]string{
		{"--register-customer-removal-journal-projection", projection},
		{"--register-customer-removal-journal-projection", projection, "--check-public"},
		{"--register-customer-removal-journal-projection", projection, "--migrate"},
		{"--register-customer-removal-journal-projection", projection, "--register-customer-removal-journal-projection", projection},
		{"--register-customer-removal-journal-projection="},
	} {
		var output bytes.Buffer
		err := runWithListen(t.Context(), args, &output, refusedListener)
		if !errors.Is(err, runtimeapp.ErrConfig) || output.Len() != 0 {
			t.Fatalf("register command refused without its private configuration result: %v", err)
		}
	}
}

func TestPairedRemovalFixtureRequiresAnExclusivePrivateProjection(t *testing.T) {
	configuredPublicArtifact(t)
	const flag = "--seed-paired-removal-fixture-projection"
	projection := filepath.Join(t.TempDir(), "missing-fixture")
	refusedListener := func(_, _ string) (net.Listener, error) {
		t.Fatal("fixture seeding opened a listener")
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
			t.Fatalf("fixture seeding must refuse invalid configuration without printing it: %v", err)
		}
	}
}

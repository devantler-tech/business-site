package main

import (
	"errors"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/runtimeapp"
)

func TestGoogleCalendarVerificationRejectsOtherCommands(t *testing.T) {
	configuredPublicArtifact(t)
	current := publicProfile
	publicProfile = "production-template"
	t.Cleanup(func() { publicProfile = current })
	projection := filepath.Join(t.TempDir(), "google-calendar.json")
	for _, args := range [][]string{
		{"--verify-google-calendar-projection", projection},
		{"--verify-google-calendar-projection", projection, "--listen", "127.0.0.1:0"},
		{"--verify-google-calendar-projection", projection, "--verify-icloud-calendar-projection", projection},
		{"--verify-google-calendar-projection", projection, "--verify-google-calendar-projection", projection},
		{"--verify-google-calendar-projection", projection, "--migrate"},
		{"--verify-google-calendar-projection", "relative.json"},
	} {
		var output strings.Builder
		err := runWithListen(t.Context(), args, &output, func(_, _ string) (net.Listener, error) {
			t.Fatal("calendar verification started the public runtime")
			return nil, nil
		})
		if !errors.Is(err, runtimeapp.ErrGoogleCalendarVerification) || output.Len() != 0 {
			t.Fatalf("failed verification returned output or an unexpected error: %v", err)
		}
	}
}

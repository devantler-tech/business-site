package main

import (
	"errors"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/runtimeapp"
)

func TestCalendarVerificationRejectsOtherCommands(t *testing.T) {
	configuredPublicArtifact(t)
	current := publicProfile
	publicProfile = "production-template"
	t.Cleanup(func() { publicProfile = current })
	projection := filepath.Join(t.TempDir(), "calendar.json")
	assertRefused := func(t *testing.T, want error, args ...string) {
		t.Helper()
		var output strings.Builder
		err := runWithListen(t.Context(), args, &output, func(_, _ string) (net.Listener, error) {
			t.Fatal("calendar verification started the public runtime")
			return nil, nil
		})
		if !errors.Is(err, want) || output.Len() != 0 {
			t.Fatalf("failed verification returned output or an unexpected error: %v", err)
		}
	}
	const google = "--verify-google-calendar-projection"
	const iCloud = "--verify-icloud-calendar-projection"
	const stalwart = "--verify-stalwart-calendar-projection"
	for _, provider := range []struct {
		name string
		flag string
		err  error
	}{
		{"Google", google, runtimeapp.ErrGoogleCalendarVerification},
		{"iCloud", iCloud, runtimeapp.ErrICloudCalendarVerification},
		{"Stalwart", stalwart, runtimeapp.ErrStalwartCalendarVerification},
	} {
		t.Run(provider.name, func(t *testing.T) {
			assertRefused(t, provider.err, provider.flag, projection)
			assertRefused(t, provider.err, provider.flag, projection, "--listen", "127.0.0.1:0")
			assertRefused(t, provider.err, provider.flag, projection, provider.flag, projection)
			assertRefused(t, provider.err, provider.flag, projection, "--migrate")
			assertRefused(t, provider.err, provider.flag, "relative.json")
		})
	}
	assertRefused(t, runtimeapp.ErrGoogleCalendarVerification, google, projection, iCloud, projection)
	assertRefused(t, runtimeapp.ErrICloudCalendarVerification, iCloud, projection, stalwart, projection)
}

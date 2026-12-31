package runtimeapp

import (
	"os"
	"testing"

	"github.com/open-feature/go-sdk/openfeature"
)

func TestProjectedPaceSuggestions(t *testing.T) {
	checkSuggestionProjection(t, "PORTAL_PACE_SUGGESTIONS_FLAG", "portal-pace-suggestions")
}

func checkSuggestionProjection(t *testing.T, setting, capability string) {
	t.Helper()
	const on = `{"defaultVariant":"on","variants":[{"name":"on","value":true}]}`
	for _, tc := range []struct {
		name, line string
		want       bool
	}{
		{"absent", "", false},
		{"off", setting + `={"defaultVariant":"off","variants":[{"name":"off","value":false}]}`, false},
		{"on", setting + "=" + on, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			unsetPortalEnvironment(t)
			settings := fictionalDependencies()
			settings["PORTAL_IDENTITY_PROFILE"], settings["PORTAL_IDENTITY_FLAG"] = "production", on
			contents := settingsText(settings) + tc.line + "\n"
			if err := ApplyPortalSettingsProjection(projectedIdentityFixture(t, []byte(contents), 0440)); err != nil {
				t.Fatal(err)
			}
			cfg, err := ReadConfig(os.Getenv)
			if err != nil {
				t.Fatal(err)
			}
			provider, err := IdentityProvider(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(provider.(interface{ Shutdown() }).Shutdown)
			value := provider.BooleanEvaluation(t.Context(), capability, !tc.want, openfeature.FlattenedContext{})
			if value.ResolutionDetail().ErrorCode != "" || value.Value != tc.want {
				t.Fatalf("%s projected as %t, want %t", capability, value.Value, tc.want)
			}
		})
	}
}

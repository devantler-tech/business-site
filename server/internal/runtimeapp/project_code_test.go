package runtimeapp

import (
	"errors"
	"testing"
)

func TestProjectCodeTokenIsOptionalAndConfined(t *testing.T) {
	const key = "PORTAL_PROJECT_CODE_TOKEN_PROJECTION_FILE"
	settings := map[string]string{key: "/private/project-code/token"}
	if _, err := ReadConfig(settingsEnv(withPortal(settings))); err != nil {
		t.Error("a complete setting was refused")
	}
	if _, err := ReadConfig(settingsEnv(withPortal(map[string]string{key: "relative-token"}))); !errors.Is(err, ErrConfig) {
		t.Error("a relative file was accepted")
	}
	if _, err := ReadConfig(settingsEnv(settings)); !errors.Is(err, ErrConfig) {
		t.Error("the setting was accepted without the portal")
	}
	requireProjected(t, key)
}

package runtimeapp

import "testing"

func TestProjectedApplicationSuggestions(t *testing.T) {
	checkSuggestionProjection(t, "PORTAL_APPLICATION_SUGGESTIONS_FLAG", "portal-application-suggestions")
}

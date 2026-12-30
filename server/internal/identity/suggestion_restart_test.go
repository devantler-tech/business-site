package identity

import "testing"

func TestWorkLeaseSuggestionRestartBeforeSweep(t *testing.T) {
	r, p := newSuggestion(t)
	event := readySuggestion(t, r, p)
	ageSuggestionPreview(t, r, 720)
	suggestionChoice(t, r, p, event, "enable", "")
	panel := suggestionState(t, r, p)
	if !panel.Enabled || panel.Items[0].State != "withdrawn" {
		t.Fatal("fresh opt-in lost before sweep")
	}
	r.idle(t, "after new opt-in")
	panel = suggestionState(t, r, p)
	if !panel.Enabled || len(panel.Items) != 2 || panel.Items[0].State != "build" {
		t.Fatal("sweep erased fresh opt-in")
	}
}

package identity

// cspell:words kunden godkendte forslaget forhånd sagde

import (
	"strings"
	"testing"
)

func TestWorkApprovalSuggestionDetailAutomatic(t *testing.T) {
	r, p := newSuggestion(t)
	enableAutomatic(t, r, p)
	// Distinguish the Copenhagen date from both the UTC date and publication.
	fixtureExec(t, r.owner, `UPDATE portal_suggestion_events SET recorded_at='2025-02-01 23:30:00+00'`)
	automaticBuild(t, r, "menu")
	suggestionActivityFlags(t, r, automaticFlags())
	const advance = "The customer approved this suggestion in advance"
	const original = "2 Feb 2025 00:30"
	requireSuggestionActivity(t, r, "en", advance, "Waiting for capacity")
	before := suggestionActivity(t, r, proposalRequestID, "en")
	if !strings.Contains(before.History[0].Text, original) {
		t.Fatal("missing date of advance approval")
	}
	suggestionActivityFlags(t, r, suggestionFlags())
	requireSuggestionActivity(t, r, "en", "Suggestion ready for the customer", "Waiting for the customer")
	if r.svc.agentActivityCurrent(t.Context(), r.operator, before) || strings.Contains(suggestionTimeline(t, r, proposalRequestID, "en"), original) {
		t.Fatal("pending automatic choice survived the switch")
	}
	suggestionActivityFlags(t, r, automaticFlags())
	publishSuggestion(t, r, claimSuggestion(t, r, "publish"))
	suggestionChoice(t, r, p, suggestionState(t, r, p).Event, "ask", "")
	panel := suggestionState(t, r, p)
	suggestionChoice(t, r, p, panel.Event, "automatic", panel.Consent("en"))
	for _, tc := range []struct{ lang, actor, date, wrong string }{
		{"en", advance, original, "You said yes"},
		{"da", "Kunden godkendte forslaget på forhånd", "02.02.2025 00.30", "Du sagde ja"},
	} {
		text := suggestionTimeline(t, r, proposalRequestID, tc.lang)
		if strings.Count(text, tc.actor) != 1 || strings.Count(text, tc.date) != 1 || strings.Contains(text, tc.wrong) || strings.Contains(text, automaticWording(tc.lang)) {
			t.Fatalf("automatic acceptance lost its customer or its original date: %s", text)
		}
	}
}

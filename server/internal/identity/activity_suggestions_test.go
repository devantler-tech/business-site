package identity

// cspell:words forslaget afventer kunden godkendte afviste trukket tilbage svar genvej menuen

import (
	"strings"
	"testing"

	"github.com/open-feature/go-sdk/openfeature/memprovider"
)

func suggestionActivityFlags(t *testing.T, r *reportFixture, flags map[string]memprovider.InMemoryFlag) {
	t.Helper()
	flags["portal-agent-activity"] = agentHistoryFlags()["portal-agent-activity"]
	setEligibilityFlags(t, r.browserFixture, flags)
}

func suggestionActivity(t *testing.T, r *reportFixture, project, lang string) *agentActivity {
	t.Helper()
	a, err := r.svc.readAgentActivity(t.Context(), r.operator, lang, project)
	if err != nil || a == nil {
		t.Fatal("missing operator activity", err)
	}
	return a
}

func suggestionTimeline(t *testing.T, r *reportFixture, project, lang string) string {
	t.Helper()
	var history strings.Builder
	for _, event := range suggestionActivity(t, r, project, lang).History {
		if event.Date == "" {
			t.Fatal("undated event")
		}
		history.WriteString(event.Text)
		history.WriteByte('\n')
	}
	return history.String()
}

func requireSuggestionActivity(t *testing.T, r *reportFixture, lang, action, next string) {
	t.Helper()
	a := suggestionActivity(t, r, "", lang)
	if len(a.Projects) != 1 || a.Projects[0].Request != proposalRequestID || len(a.Needs) != 0 {
		t.Fatal("the suggestion created another project or operator decision")
	}
	project := a.Projects[0]
	if project.Next != next || project.Recent != auditLabel(lang, "Nothing delivered", "Intet leveret") || project.Website == fictionalPreviewURL {
		t.Fatalf("preview presented as a delivery or wrong next step: %+v", project)
	}
	summary := auditLabel(lang, "A shortcut to the menu.", "En genvej til menuen.")
	for _, text := range []string{project.Now, suggestionTimeline(t, r, proposalRequestID, lang)} {
		if strings.Count(text, action) != 1 || !strings.Contains(text, summary) || strings.Contains(text, fictionalPreviewURL) || strings.Contains(text, "Pace suggestion. Customer request") {
			t.Fatalf("missing or duplicate %q in %s", action, text)
		}
	}
}

func TestWorkApprovalSuggestionDetailChoices(t *testing.T) {
	r, p := newSuggestion(t)
	event := readySuggestion(t, r, p)
	suggestionActivityFlags(t, r, suggestionFlags())
	requireSuggestionActivity(t, r, "en", "Suggestion ready for the customer", "Waiting for the customer")
	requireSuggestionActivity(t, r, "da", "Forslaget er klar til kunden", "Afventer kunden")
	shown := suggestionActivity(t, r, "", "en")
	if suggestionTimeline(t, r, thirdFixtureRequest, "en") != "" {
		t.Fatal("suggestion crossed projects")
	}
	for _, gate := range []string{"portal-pace-suggestions", "portal-pace-work", "portal-work-delivery"} {
		suggestionActivityFlags(t, r, without(suggestionFlags(), gate))
		if r.svc.agentActivityCurrent(t.Context(), r.operator, shown) || strings.Contains(suggestionTimeline(t, r, proposalRequestID, "en"), "shortcut") || len(suggestionActivity(t, r, "", "en").Projects) != 0 {
			t.Fatalf("suggestion survived %s", gate)
		}
	}
	suggestionActivityFlags(t, r, suggestionFlags())
	suggestionChoice(t, r, p, event, "refuse", "")
	requireSuggestionActivity(t, r, "en", "The customer declined the suggestion", "No work waiting")
	requireSuggestionActivity(t, r, "da", "Kunden afviste forslaget", "Intet arbejde venter")
	lease := buildSuggestion(t, r)
	if err := r.svc.releaseWork(t.Context(), r.worker, offerSuggestion(t, r, lease, "contrast"), admitted); err != nil {
		t.Fatal(err)
	}
	suggestionChoice(t, r, p, suggestionState(t, r, p).Event, "accept", "")
	requireSuggestionActivity(t, r, "en", "The customer accepted the suggestion", "Waiting for capacity")
	requireSuggestionActivity(t, r, "da", "Kunden godkendte forslaget", "Afventer ledig tid")
	page := mustPage(t, r.browserFixture, progressOperatorPath+"?lang=en")
	_, entries, _ := strings.Cut(page, `id="agent-history"`)
	timeline, _, _ := strings.Cut(entries, "</section>")
	expectText(t, timeline, "The customer accepted the suggestion", "The customer declined the suggestion")
	expectText(t, mustPage(t, r.browserFixture, overviewPath+"en"), "The customer accepted the suggestion")
}

func TestWorkApprovalSuggestionDetailExpiry(t *testing.T) {
	r, p := newSuggestion(t)
	readySuggestion(t, r, p)
	suggestionActivityFlags(t, r, suggestionFlags())
	ageSuggestionPreview(t, r, 720)
	requireSuggestionActivity(t, r, "en", "The suggestion was withdrawn", "No work waiting")
	r.idle(t, "withdrawal recorded")
	requireSuggestionActivity(t, r, "da", "Forslaget blev trukket tilbage", "Intet arbejde venter")
	if strings.Contains(suggestionTimeline(t, r, proposalRequestID, "en"), "accepted the suggestion") {
		t.Fatal("silence became acceptance")
	}
}

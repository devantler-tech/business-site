package identity

// cspell:words filen styrer offentliggørelse betalende kunder kommer først
// cspell:words gyldige beholder valg læses vælg linje

import (
	"html"
	"strings"
	"testing"
)

func renderApplicationChoices(t *testing.T, name string, model any) string {
	t.Helper()
	var page strings.Builder
	if err := browserPage.ExecuteTemplate(&page, name, model); err != nil {
		t.Fatal(err)
	}
	return html.UnescapeString(page.String())
}

func TestSuggestionEligibilityApplicationSettingsComeFromTheFile(t *testing.T) {
	copyText := suggestionCopy{What: "Menu"}
	const link = `href="https://github.com/devantler-tech/sample-guide/blob/HEAD/.github/devantler-tech.yaml"`
	for lang, note := range map[string]string{"en": "Paying customers come first.", "da": "Betalende kunder kommer først."} {
		panel := suggestionPanel{Owner: true, Enabled: true, Automatic: true, AutoAvailable: true, Paid: true, CanUndo: true,
			SourceRepository: suggestionRepository, SourcePace: "pace-slow",
			Items: []suggestionView{
				{State: "ready", Preview: suggestionPreview{URL: "https://preview.example.test/", EN: copyText, DA: copyText}},
				{State: "live", Automatic: true, WorkEvent: 42, URL: "https://guide.example.test/"},
			},
		}
		render := func() string {
			t.Helper()
			return renderApplicationChoices(t, "work-suggestions", requestPageData{pageData: pageData{Lang: lang}, Suggestions: panel})
		}
		for _, automatic := range []bool{true, false} {
			panel.Automatic = automatic
			body := render()
			for _, text := range []string{link, note, "Slow Pace", `value="accept"`, `value="change"`, `value="refuse"`, `value="undo"`} {
				if !strings.Contains(body, text) {
					t.Fatalf("%s: missing %s", lang, text)
				}
			}
			for _, action := range []string{"disable", "enable", "ask", "automatic"} {
				if strings.Contains(body, `value="`+action+`"`) {
					t.Fatalf("%s: the file controls %s", lang, action)
				}
			}
		}
		masked, err := redactAgentModel(requestPageData{Suggestions: panel})
		if err != nil {
			t.Fatal(err)
		}
		hidden := masked.(requestPageData).Suggestions
		if hidden.SourceLink() != "" || hidden.SourcePlan(lang) != "" || hidden.SourceRepository == panel.SourceRepository || hidden.SourcePace == panel.SourcePace {
			t.Fatal("the machine view exposed the registration")
		}
		panel.Owner, panel.CanUndo = false, false
		operator := renderApplicationChoices(t, "work-suggestions", triagePageData{pageData: pageData{Lang: lang}, Suggestions: panel})
		if !strings.Contains(operator, link) || strings.Contains(operator, "<form") {
			t.Fatal("the operator should see the file and no controls")
		}
		panel = suggestionPanel{Owner: true, SourceRepository: suggestionRepository}
		if !panel.Visible() || !strings.Contains(render(), link) || strings.Contains(render(), "<form") {
			t.Fatal("the file must remain visible after turning off suggestions and Pace")
		}
		panel.SourceRepository, panel.SourcePace = "outside/PRIVATE", "PRIVATE"
		if body := render(); strings.Contains(body, "PRIVATE") || strings.Contains(body, "github.com/") {
			t.Fatal("an invalid source or Pace reached the page")
		}
		panel = suggestionPanel{Owner: true, Paid: true}
		if body := render(); !strings.Contains(body, `value="enable"`) || strings.Contains(body, applicationFilePath) {
			t.Fatal("the customer no longer chooses on the project page")
		}
	}
}

func TestSuggestionEligibilityApplicationMistakesInBothLanguages(t *testing.T) {
	_, problems := readSuggestionFiles(t.Context(), fixtureFiles{
		names: []string{suggestionRepository, "devantler-tech/offline"},
		files: map[string]string{suggestionRepository: suggestionFile + "    suggestions: {enabled: true, goLive: PRIVATE}\n",
			"devantler-tech/offline": ""},
	}, true)
	for lang, phrases := range map[string][]string{
		"en": {"We keep the last valid settings", "line 7: use ask or automatic for goLive", "the file can't be read"},
		"da": {"Vi beholder de seneste gyldige valg", "Linje 7. Vælg ask eller automatic for goLive", "Filen kan ikke læses."},
	} {
		page := triagePageData{pageData: pageData{Lang: lang}, Applications: applicationAttention{Mistakes: problems, Choices: true}}
		body := renderApplicationChoices(t, "triage.html", page)
		if strings.Contains(body, "PRIVATE") {
			t.Fatal("the page exposed the invalid setting")
		}
		for _, text := range phrases {
			if !strings.Contains(body, text) {
				t.Fatalf("%s: missing %s", lang, text)
			}
		}
		page.Applications.Choices = false
		off := renderApplicationChoices(t, "triage.html", page)
		if strings.Contains(off, phrases[0]) || !strings.Contains(off, `<span lang="en">the file can't be read</span>`) {
			t.Fatal("the disabled switch changed the old notice")
		}
	}
}

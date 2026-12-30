package identity

import (
	"slices"
	"strings"
	"testing"
)

const (
	suggestionRepository = "devantler-tech/sample-guide"
	suggestionEntry      = `  - key: guide
    title: Guide
    product: website
    address: https://guide.example.test/
`
	suggestionPace = "    pace: pace-slow\n"
	suggestionFile = "applications:\n" + suggestionEntry + suggestionPace
)

func TestWorkEligibilityApplicationSuggestionChoices(t *testing.T) {
	files := fixtureFiles{names: []string{suggestionRepository}, files: map[string]string{}}
	for _, tc := range []struct {
		setting string
		want    applicationSuggestions
	}{
		{"", applicationSuggestions{}},
		{"    suggestions: {enabled: false}\n", applicationSuggestions{}},
		{"    suggestions: {goLive: ask, enabled: false}\n", applicationSuggestions{}},
		{"    suggestions: {enabled: true}\n", applicationSuggestions{Enabled: true}},
		{"    suggestions: {enabled: true, goLive: ask}\n", applicationSuggestions{Enabled: true}},
		{"    suggestions:\n      goLive: automatic\n      enabled: true\n", applicationSuggestions{Enabled: true, Automatic: true}},
	} {
		// The order of the fields must not matter. The second application has no Pace.
		raw := "applications:\n" + suggestionEntry + tc.setting + suggestionPace +
			strings.Replace(suggestionEntry, "key: guide", "key: index", 1)
		files.files[suggestionRepository] = raw
		got, problems := readSuggestionFiles(t.Context(), files, true)
		if len(problems) != 0 || len(got) != 2 || got[0].Suggestions != tc.want || got[0].Pace != "pace-slow" ||
			got[1].Suggestions != (applicationSuggestions{}) || got[1].Pace != "" {
			t.Fatalf("read %q as %+v with %v", tc.setting, got, problems)
		}
		old, previous := readApplicationFiles(t.Context(), files)
		off, errors := readSuggestionFiles(t.Context(), files, false)
		if !slices.Equal(old, off) || !slices.Equal(previous, errors) {
			t.Fatal("the disabled reader changed the registration rules")
		}
		if tc.setting == "" {
			if len(errors) != 0 || !slices.Equal(got, off) {
				t.Fatal("an existing file changed when the switch was turned on")
			}
		} else if len(off) != 0 || len(errors) != 1 || errors[0].Problem != "line 6: this field is not known" {
			t.Fatal("the disabled reader accepted a suggestions field")
		}
	}
}

func TestWorkEligibilityApplicationSuggestionMistakesRejectTheWholeFile(t *testing.T) {
	first := strings.Replace(suggestionEntry, "key: guide", "key: index", 1)
	for _, tc := range []struct{ field, reason string }{
		{"true", "named fields"},
		{"[enabled]", "named fields"},
		{"!unknown {enabled: true}", "named fields"},
		{"{}", "include enabled"},
		{"{goLive: ask}", "include enabled"},
		{"{goLive: automatic}", "include enabled"},
		{"{enabled: false, goLive: automatic}", "needs enabled set to true"},
		{"{enabled: true, PRIVATE: true}", "not known"},
		{"{!unknown enabled: true}", "not known"},
		{"{enabled: true, <<: {goLive: automatic}}", "not known"},
		{"{enabled: false, enabled: true}", "enabled is there twice"},
		{"{enabled: true, goLive: automatic, goLive: ask}", "goLive is there twice"},
		{"{enabled: true}\n    suggestions: {enabled: false}", "suggestions is there twice"},
		{"{enabled: 'true'}", "true or false"},
		{"{enabled: 1}", "true or false"},
		{"{enabled: yes}", "true or false"},
		{"{enabled: !!bool PRIVATE}", "true or false"},
		{"{enabled: true, goLive: true}", "ask or automatic"},
		{"{enabled: true, goLive: !unknown automatic}", "ask or automatic"},
		{"{enabled: true, goLive: PRIVATE}", "ask or automatic"},
		{"{enabled: true, goLive: [ask]}", "ask or automatic"},
		{"{enabled: true, goLive: ''}", "ask or automatic"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			raw := "applications:\n" + first + suggestionEntry + suggestionPace + "    suggestions: " + tc.field + "\n"
			requireSuggestionFileError(t, raw, tc.reason)
		})
	}
	for _, setting := range []string{"{enabled: false}", "{enabled: true, goLive: ask}", "{enabled: true, goLive: automatic}"} {
		requireSuggestionFileError(t, "applications:\n"+suggestionEntry+"    suggestions: "+setting+"\n", "need pace")
	}
	withChoice := suggestionFile + "    suggestions: {enabled: true}\n"
	requireSuggestionFileError(t, strings.Replace(withChoice, "pace-slow", "PRIVATE", 1), "pace is not one")
	requireSuggestionFileError(t, withChoice+suggestionEntry, "same key")
	requireSuggestionFileError(t, withChoice+"---\napplications: []\n", "one YAML document")
	requireSuggestionFileError(t, withChoice+strings.Repeat("#", maxApplicationFile), "too large")
}

func requireSuggestionFileError(t *testing.T, raw, reason string) {
	t.Helper()
	got, problems := readSuggestionFiles(t.Context(), fixtureFiles{
		names: []string{suggestionRepository},
		files: map[string]string{suggestionRepository: raw},
	}, true)
	if len(got) != 0 || len(problems) != 1 || problems[0].Repository != suggestionRepository ||
		!strings.Contains(problems[0].Problem, reason) || strings.Contains(problems[0].Problem, "PRIVATE") {
		t.Fatalf("wanted only %q, got %+v and %v", reason, got, problems)
	}
}

func TestWorkEligibilityApplicationSuggestionFileBoundaries(t *testing.T) {
	const (
		other       = "outside/sample"
		copyOfGuide = "devantler-tech/guide-copy"
		offline     = "devantler-tech/offline"
		separate    = "devantler-tech/handbook"
		automatic   = suggestionFile + "    suggestions: {enabled: true, goLive: automatic}\n"
	)
	files := fixtureFiles{
		names: []string{other, offline, "devantler-tech/empty", suggestionRepository, copyOfGuide, separate},
		files: map[string]string{
			other: automatic, offline: "", suggestionRepository: automatic, copyOfGuide: suggestionFile,
			separate: strings.Replace(automatic, "key: guide", "key: handbook", 1),
		},
	}
	got, problems := readSuggestionFiles(t.Context(), files, true)
	const duplicate = "another repository has an application with the same key"
	want := []applicationMistake{
		{"", "a repository isn't one of ours"}, {offline, "the file can't be read"},
		{suggestionRepository, duplicate}, {copyOfGuide, duplicate},
	}
	if len(got) != 1 || got[0].Repository != separate || got[0].Key != "handbook" || !got[0].Suggestions.Automatic ||
		!slices.Equal(problems, want) {
		t.Fatalf("read %+v with %v", got, problems)
	}
	got, problems = readSuggestionFiles(t.Context(), fixtureFiles{}, true)
	if len(got) != 0 || len(problems) != 1 || problems[0].Problem != "the list of repositories can't be read" {
		t.Fatal("an unreadable list was treated as a successful read")
	}
}

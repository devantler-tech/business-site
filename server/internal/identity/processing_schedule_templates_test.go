package identity

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func readProcessingScheduleTemplate(t *testing.T, name string) processingSchedule {
	t.Helper()
	dir := filepath.Join("..", "..", "processing-schedules")
	english, err := os.ReadFile(filepath.Join(dir, name+".en.txt"))
	if err != nil {
		t.Fatal(err)
	}
	danish, err := os.ReadFile(filepath.Join(dir, name+".da.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return normalizeProcessingSchedule(string(english), string(danish))
}

// The per-offer templates the operator pastes into the offer editor (#912) fit
// the portal's limits in both languages, but a new offer version refuses them
// until every field in braces is filled in or deleted. The filled sample passes.
func TestProcessingScheduleTemplatesNeedFilling(t *testing.T) {
	for _, name := range []string{"website", "web-app", "web-service"} {
		t.Run(name, func(t *testing.T) {
			schedule := readProcessingScheduleTemplate(t, name)
			for _, text := range []string{schedule.English, schedule.Danish} {
				if !validRequestText(text, processingScheduleLimit, true) || utf8.RuneCountInString(text) < 1500 {
					t.Fatalf("template does not fit the portal: %d code points", utf8.RuneCountInString(text))
				}
				if !strings.Contains(text, "{") || !strings.Contains(text, "}") {
					t.Fatal("template has no field to fill")
				}
				if strings.Contains(text, "[") || strings.Contains(text, "24 hours") || strings.Contains(text, "24 timer") {
					t.Error("template keeps a draft bracket or the withdrawn breach deadline")
				}
			}
			if !schedule.complete() {
				t.Fatal("a template outside the stored-evidence limits")
			}
			if schedule.filled() {
				t.Fatal("an unfilled template passed the authoring check")
			}
		})
	}
	sample := readProcessingScheduleTemplate(t, "sample-web-app")
	if !sample.complete() || !sample.filled() {
		t.Fatalf("filled sample refused: %d and %d code points", utf8.RuneCountInString(sample.English), utf8.RuneCountInString(sample.Danish))
	}
	if sample.forLanguage("da") != sample.Danish || sample.forLanguage("en") != sample.English {
		t.Error("schedule languages are crossed")
	}
}

// One brace in either language fails the authoring check for a new version,
// but not the stored-evidence contract: a schedule saved before the check keeps
// verifying. One character over the limit in either language fails the
// contract; exactly at the limit is accepted.
func TestProcessingScheduleRefusesBracesAndOverLongText(t *testing.T) {
	sample := readProcessingScheduleTemplate(t, "sample-web-app")
	for _, mark := range []string{"{", "}", "{customer name}"} {
		for _, schedule := range []processingSchedule{
			normalizeProcessingSchedule(sample.English+" "+mark, sample.Danish),
			normalizeProcessingSchedule(sample.English, mark+" "+sample.Danish),
		} {
			if schedule.filled() {
				t.Fatalf("a schedule with %q passed the authoring check", mark)
			}
			if !schedule.complete() {
				t.Fatalf("a stored schedule with %q stopped verifying", mark)
			}
		}
	}
	text := sample.English
	padded := text + strings.Repeat("x", processingScheduleLimit-utf8.RuneCountInString(text)+1)
	if normalizeProcessingSchedule(padded, text).complete() || normalizeProcessingSchedule(text, padded).complete() {
		t.Fatal("an over-long schedule was accepted")
	}
	if !normalizeProcessingSchedule(padded[:len(padded)-1], text).complete() {
		t.Fatal("a schedule at exactly the limit was refused")
	}
}

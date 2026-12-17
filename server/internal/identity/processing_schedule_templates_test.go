package identity

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// The per-offer schedule templates the operator pastes into the offer editor
// (#912) must pass the same normalization and limits the portal applies to a
// saved hosted offer, in both languages, before and after they are filled.
func TestProcessingScheduleTemplatesFitThePortal(t *testing.T) {
	dir := filepath.Join("..", "..", "processing-schedules")
	for _, name := range []string{"website", "web-app", "web-service", "sample-web-app"} {
		t.Run(name, func(t *testing.T) {
			english, err := os.ReadFile(filepath.Join(dir, name+".en.txt"))
			if err != nil {
				t.Fatal(err)
			}
			danish, err := os.ReadFile(filepath.Join(dir, name+".da.txt"))
			if err != nil {
				t.Fatal(err)
			}
			schedule := normalizeProcessingSchedule(string(english), string(danish))
			if !schedule.complete() {
				t.Fatalf("schedule refused: %d and %d code points", utf8.RuneCountInString(schedule.English), utf8.RuneCountInString(schedule.Danish))
			}
			for _, text := range []string{schedule.English, schedule.Danish} {
				if utf8.RuneCountInString(text) < 1500 {
					t.Error("schedule lost its text")
				}
				if strings.Contains(text, "[") || strings.Contains(text, "24 hours") || strings.Contains(text, "24 timer") {
					t.Error("schedule keeps a draft bracket or the withdrawn breach deadline")
				}
				if strings.HasPrefix(name, "sample-") && strings.ContainsAny(text, "{}") {
					t.Error("filled sample keeps a field to fill")
				}
			}
			if schedule.forLanguage("da") != schedule.Danish || schedule.forLanguage("en") != schedule.English {
				t.Error("schedule languages are crossed")
			}
		})
	}
}

// One character over the limit in either language refuses the whole schedule.
func TestProcessingScheduleTemplateLimitControl(t *testing.T) {
	english, err := os.ReadFile(filepath.Join("..", "..", "processing-schedules", "web-service.en.txt"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.TrimSpace(string(english))
	padded := text + strings.Repeat("x", processingScheduleLimit-utf8.RuneCountInString(text)+1)
	if normalizeProcessingSchedule(padded, text).complete() || normalizeProcessingSchedule(text, padded).complete() {
		t.Fatal("an over-long schedule was accepted")
	}
	if !normalizeProcessingSchedule(padded[:len(padded)-1], text).complete() {
		t.Fatal("a schedule at exactly the limit was refused")
	}
}

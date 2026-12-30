package workerapi

import (
	"testing"
)

func TestQuestionDecisionsRequireSpecificStopReasons(t *testing.T) {
	for _, reason := range []string{"offer", "promise", "terms", "approval", "unsupported", "infrastructure", "money", "law", "security", "irreversible", "doubt"} {
		for _, verdict := range []string{"pass", "rewrite", "stop", "edit"} {
			d := QuestionDecision{Event: 1, Decision: verdict, Reason: reason}
			if d.Valid() != (verdict == "stop") {
				t.Fatalf("unexpected decision %q for %q", verdict, reason)
			}
		}
	}
	for _, reason := range []string{"", "large", "wording", "contact", "deadline", "unknown"} {
		d := QuestionDecision{Event: 1, Decision: "stop", Reason: reason}
		if d.Valid() {
			t.Fatalf("%q is not a reason to interrupt the maintainer", reason)
		}
	}
	for _, verdict := range []string{"pass", "rewrite"} {
		d := QuestionDecision{Decision: verdict}
		if d.Valid() {
			t.Fatal("missing event")
		}
		d.Event = 1
		if !d.Valid() {
			t.Fatal("missing decision", verdict)
		}
	}
}

func TestQuestionResultNeverCarriesPrivateText(t *testing.T) {
	for _, code := range []string{"length", "plain-text", "amount", "link", "email", "phone", "review", "rewrite", "limit", "waiting", "blocked"} {
		result := QuestionResult{Status: code}
		if !result.Valid() {
			t.Fatalf("missing status %q", code)
		}
		result.Status += " Which page should show the menu?"
		if result.Valid() {
			t.Fatal("status disclosed the question")
		}
	}
}

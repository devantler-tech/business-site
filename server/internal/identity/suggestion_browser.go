package identity

// cspell:words mål omfang tidligere hastighed tilgængelighed besøgstal

import (
	"strings"
	"time"
)

type suggestionPanel struct {
	Owner, Enabled, Paid bool
	Event                int64
	Items                []suggestionView
}

func (panel suggestionPanel) Visible() bool {
	return panel.Paid || panel.Enabled || len(panel.Items) != 0
}

type suggestionView struct {
	State       string
	Created     time.Time
	Preview     suggestionPreview
	Reason, URL string
}

// Only the first opt-in can precede the project's first event. A refusal
// does not need a reason. A change becomes a request and needs its own text.
func validSuggestionAnswer(feedback projectFeedback, event int64) bool {
	switch feedback.Answer {
	case "enable":
		return feedback.Details == ""
	case "disable", "accept":
		return event > 0 && feedback.Details == ""
	case "refuse":
		return event > 0 && (feedback.Details == "" || validRequestText(feedback.Details, 1000, true))
	case "change":
		return event > 0 && validRequestText(feedback.Details, 1000, true)
	}
	return false
}

func (v suggestionView) Copy(lang string) suggestionCopy {
	if lang == "da" {
		return v.Preview.DA
	}
	return v.Preview.EN
}

// Show what informed the idea without disclosing visitor counts, private
// answers or the identifiers in the signed preview.
func (v suggestionView) Sources(lang string) string {
	names := map[string][2]string{
		"goals":         {"project goals", "projektets mål"},
		"scope":         {"agreed work", "det aftalte arbejde"},
		"requests":      {"past requests", "tidligere opgaver"},
		"answers":       {"past answers", "tidligere svar"},
		"faults":        {"faults", "fejl"},
		"accessibility": {"accessibility", "tilgængelighed"},
		"speed":         {"speed", "hastighed"},
		"visitors":      {"visitor numbers", "besøgstal"},
	}
	var labels []string
	for _, code := range v.Preview.Sources {
		if pair, ok := names[code]; ok {
			label := pair[0]
			if lang == "da" {
				label = pair[1]
			}
			labels = append(labels, label)
		}
	}
	return strings.Join(labels, ", ")
}

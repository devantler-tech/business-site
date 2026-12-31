package identity

// cspell:words mål omfang tidligere hastighed tilgængelighed besøgstal
// cspell:words offentliggøre tjekket forslag spørge koste spørger altid åbningstider juridiske tekster
// cspell:words udsagn formularer indsamler ændring bevare gange slår automatisk offentliggørelse

import (
	"strconv"
	"strings"
	"time"
)

type suggestionPanel struct {
	Owner, Enabled, Paid                  bool
	Automatic, AutoAvailable, AutoStopped bool
	AutoPaused                            bool
	SourceRepository, SourcePace          string
	CanUndo                               bool // an agent can only change a website that we still host
	Focus                                 int64
	Event                                 int64
	Items                                 []suggestionView
}

func (panel suggestionPanel) AutoChosen() bool {
	return panel.Automatic || panel.AutoPaused
}

func (panel suggestionPanel) Visible() bool {
	return panel.SourceRepository != "" || panel.Paid || panel.Enabled || len(panel.Items) != 0
}

func (panel suggestionPanel) SourceLink() string {
	if !projectRepositoryName.MatchString(panel.SourceRepository) {
		return ""
	}
	return "https://github.com/" + panel.SourceRepository + "/blob/HEAD/" + applicationFilePath
}

func (panel suggestionPanel) SourcePlan(lang string) string {
	plan := orderAddon{ID: panel.SourcePace}
	if !isPaceAddon(plan) {
		return ""
	}
	return plan.Title(lang)
}

type suggestionView struct {
	State       string
	Created     time.Time
	Preview     suggestionPreview
	Reason, URL string
	WorkEvent   int64
	Automatic   bool
}

// The page and the stored grant refer to the same words in the same language.
func automaticWording(lang string) string {
	if lang == "da" {
		return "Vores AI-agenter må offentliggøre et tjekket forslag uden at spørge hver gang. Det skal passe til det aftalte arbejde og må ikke koste ekstra. " +
			"Vi spørger altid først, hvis vi vil ændre dine priser, kontaktoplysninger, åbningstider eller juridiske tekster. " +
			"Det samme gælder nye udsagn om din virksomhed, login, betaling og formularer, der indsamler personoplysninger. Vi spørger også, før vi fjerner noget. " +
			"Vælg Fortryd ved en ændring. En agent skal fjerne den og bevare senere ændringer. Hvis du fortryder to gange i træk, slår vi automatisk offentliggørelse fra."
	}
	return "Our AI agents can publish a checked suggestion without asking each time. It must fit the agreed work and cost nothing extra. " +
		"We always ask before changing your prices, contact details, opening hours or legal text. " +
		"The same goes for new claims about your business, sign-in, payments and forms that collect personal data. We also ask before removing anything. " +
		"Choose Undo beside a change. An agent needs to undo it and keep later changes. If you undo two in a row, we turn automatic publishing off."
}

func (panel suggestionPanel) Wording(lang string) string {
	return automaticWording(lang)
}

func (panel suggestionPanel) Consent(lang string) string {
	return lang + ":" + workProofDigest(automaticWording(lang))
}

// Only the first opt-in can precede the project's first event. A refusal
// does not need a reason. A change becomes a request and needs its own text.
func validSuggestionAnswer(feedback projectFeedback, event int64) bool {
	switch feedback.Answer {
	case "enable":
		return feedback.Details == ""
	case "disable", "accept", "ask":
		return event > 0 && feedback.Details == ""
	case "automatic":
		lang, digest, ok := strings.Cut(feedback.Details, ":")
		return event > 0 && ok && (lang == "en" || lang == "da") && validWorkDigest(digest)
	case "undo":
		change, err := strconv.ParseInt(feedback.Details, 10, 64)
		return event > 0 && err == nil && change > 0 && strconv.FormatInt(change, 10) == feedback.Details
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

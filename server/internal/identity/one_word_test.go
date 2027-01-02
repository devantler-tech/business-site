package identity

import (
	"regexp"
	"strings"
	"testing"
)

// The document a customer accepts is a proposal, in the terms, on the website and on the
// accept button. An offer is the introductory offer, or what we sell.
func TestCustomersReadOneWordForTheProposal(t *testing.T) {
	offer := regexp.MustCompile(`(?i)\boffers?\b`)
	markup := regexp.MustCompile(`(?s)\{\{.*?\}\}|<[^>]*>`)
	// The pages choose between the languages with .Words "English" "Danish". That text is
	// part of the page too, although it stands inside the markup.
	english := regexp.MustCompile("\\.Words\\s+(?:\"([^\"]*)\"|`([^`]*)`)")
	for page, allowed := range map[string][]string{
		"requests.html": {"I offer services to customers", "before I can make an offer."},
		// Only an operator reads these two.
		"portal.html":         {"You can still view the saved offers on the request.", "Open offer draft"},
		"contact.html":        nil,
		"included-tasks.html": nil,
		"project-news.html":   nil,
		"project-hours.html":  nil,
		"issue-report.html":   nil,
		"sign-up.html":        nil,
		"work-review.html":    nil,
	} {
		source, err := browserFiles.ReadFile("web/" + page)
		if err != nil {
			t.Fatal(err)
		}
		text := markup.ReplaceAllString(string(source), "\n")
		for _, words := range english.FindAllStringSubmatch(string(source), -1) {
			text += "\n" + markup.ReplaceAllString(words[1]+words[2], "\n")
		}
		for _, sentence := range allowed {
			if !strings.Contains(text, sentence) {
				t.Errorf("%s no longer has the exception %q", page, sentence)
			}
			text = strings.ReplaceAll(text, sentence, "")
		}
		for line := range strings.SplitSeq(text, "\n") {
			if offer.MatchString(line) {
				t.Errorf("%s calls the proposal an offer: %q", page, strings.TrimSpace(line))
			}
		}
	}

	withoutVAT := saleVAT{Treatment: vatEUReverse}.offerNote("en", projectProposal{}, nil)
	expectText(t, withoutVAT, "without VAT")
	texts := []string{withoutVAT, saleVAT{}.offerNote("en", projectProposal{}, nil)}
	for _, updated := range []bool{false, true} {
		message := offerMail{Lang: "en", Updated: updated}.message("https://portal.example.invalid/portal", "freja@example.invalid")
		texts = append(texts, message.Subject, message.Body)
	}
	for _, stage := range []requestStage{"proposal-ready", "proposal-accepted", "proposal-declined", "proposal-withdrawn", "project-started"} {
		texts = append(texts, stage.Label("en"))
	}
	for _, text := range texts {
		if offer.MatchString(text) {
			t.Errorf("a text calls the proposal an offer: %q", text)
		}
	}
}

package identity

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// A button that needs a ticked box is greyed out until the box is ticked, and the page
// says why. This covers every form, so a new one can't leave it out.
func TestEveryRequiredTickBoxHoldsItsButton(t *testing.T) {
	pages, err := fs.Glob(browserFiles, "web/*.html")
	if err != nil {
		t.Fatal(err)
	}
	form := regexp.MustCompile(`(?s)<form\b[^>]*>.*?</form>`)
	box := regexp.MustCompile(`<input[^>]*type="checkbox"[^>]* required`)
	found := 0
	for _, page := range pages {
		source, err := fs.ReadFile(browserFiles, page)
		if err != nil {
			t.Fatal(err)
		}
		held := 0
		for _, markup := range form.FindAllString(string(source), -1) {
			if !box.MatchString(markup) {
				continue
			}
			held += len(box.FindAllString(markup, -1))
			opening, _, _ := strings.Cut(markup, "\n")
			hint := max(strings.Index(markup, `{{template "consent-hint"`), strings.Index(markup, `<p data-consent-hint hidden>`))
			boxes := box.FindAllStringIndex(markup, -1)
			if !strings.HasPrefix(markup, `<form data-consent `) && !strings.Contains(opening, ` data-consent `) ||
				hint < boxes[len(boxes)-1][0] || strings.LastIndex(markup, "<button") < hint {
				t.Errorf("%s: this form doesn't wait for its tick box or say why: %s", page, opening)
			}
		}
		if all := len(box.FindAllString(string(source), -1)); all != held {
			t.Errorf("%s: %d of %d required tick boxes are outside a form", page, all-held, all)
		}
		found += held
	}
	if found < 16 {
		t.Fatalf("only %d required tick boxes were examined", found)
	}
}

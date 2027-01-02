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

// Whatever deletes or removes something is red everywhere, and says what it does. A text to type
// holds its button until it matches.
func TestEveryDeletionIsRed(t *testing.T) {
	pages, err := fs.Glob(browserFiles, "web/*.html")
	if err != nil {
		t.Fatal(err)
	}
	control := regexp.MustCompile(`(?s)<(button|a)\b((?:[^>{]|\{\{.*?\}\})*)>(.*?)</(?:button|a)>`)
	destructive := regexp.MustCompile(`\b(Delete|Remove|Disconnect)\b|customer-(delete|remove)-label`)
	condition := regexp.MustCompile(`\{\{(?:else )?if [^}]*\}\}`)
	red := regexp.MustCompile(`class="[^"]*danger-(button|link)[^"]*"`)
	typed := regexp.MustCompile(`<input id="(?:confirm-(?:account-deletion|workspace|purge)|delete-name)"[^\n]*`)
	found, held := 0, 0
	for _, page := range pages {
		source, err := fs.ReadFile(browserFiles, page)
		if err != nil {
			t.Fatal(err)
		}
		for _, part := range control.FindAllStringSubmatch(string(source), -1) {
			if !destructive.MatchString(condition.ReplaceAllString(part[3], "")) {
				continue
			}
			found++
			if !red.MatchString(part[2]) {
				t.Errorf("%s: this deletion isn't red: %s", page, part[0])
			}
		}
		for _, field := range typed.FindAllString(string(source), -1) {
			held++
			if !strings.Contains(field, ` data-match="`) {
				t.Errorf("%s: this deletion doesn't wait for its text: %s", page, field)
			}
		}
	}
	if found < 12 || held != 4 {
		t.Fatalf("examined only %d deletions and %d typed texts", found, held)
	}
	t.Run("revocations ask first", func(t *testing.T) { checkRevocationsAskFirst(t, pages) })
}

// A withdrawal can't be undone, so its form lies behind a line that is opened first. That works without JavaScript.
func checkRevocationsAskFirst(t *testing.T, pages []string) {
	form := regexp.MustCompile(`<form method="post" action="[^"]*revo(?:ke|cations)[^"]*">`)
	found := 0
	for _, page := range pages {
		source, err := fs.ReadFile(browserFiles, page)
		if err != nil {
			t.Fatal(err)
		}
		for _, at := range form.FindAllIndex(source, -1) {
			found++
			before := string(source[:at[0]])
			if opened := strings.LastIndex(before, "<details"); opened < 0 || strings.Contains(before[opened:], "</details>") || !strings.Contains(before[opened:], "</summary>") {
				t.Errorf("%s: this revocation happens at once: %s", page, source[at[0]:at[1]])
			}
		}
	}
	if found < 3 {
		t.Fatalf("found %d revocations, so the search no longer matches the pages", found)
	}
}

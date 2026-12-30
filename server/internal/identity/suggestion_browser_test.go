package identity

// cspell:words forslag forslaget genvej menuen hurtigere klik tilgængelighed ændring

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func suggestionCustomer(b *browserFixture, p Principal) {
	b.signOut()
	b.as(p.subject)
	b.finish(b.start())
}

func suggestionSection(t *testing.T, b *browserFixture, path, lang string) string {
	t.Helper()
	_, panel, _ := strings.Cut(mustPage(t, b, path+"?lang="+lang), `id="work-suggestions"`)
	panel, _, _ = strings.Cut(panel, "</section>")
	return panel
}

func suggestionForm(t *testing.T, section, action string) url.Values {
	t.Helper()
	for form := range strings.SplitSeq(section, "</form>") {
		if strings.Contains(form, `name="outcome" value="`+action+`"`) {
			values := workNativeForm(t, form+"</form>", "progress-answer")
			values.Set("outcome", action)
			return values
		}
	}
	t.Fatalf("no %s form on project", action)
	return nil
}

func postSuggestionForm(t *testing.T, b *browserFixture, form url.Values, want int) {
	t.Helper()
	status, _, h := b.request(http.MethodPost, progressCustomerPath+"/progress-answer", form, b.site.URL)
	if status != want || status == http.StatusSeeOther && h.Get("Location") != progressCustomerPath+"?lang="+form.Get("lang")+"#work-suggestions" {
		t.Fatalf("unexpected result on %s: got %d want %d", form.Get("outcome"), status, want)
	}
}

func TestWorkApprovalSuggestionSettingsOnProject(t *testing.T) {
	r, p := newSuggestion(t)
	b := r.browserFixture
	suggestionCustomer(b, p)
	page := func() string { return suggestionSection(t, b, progressCustomerPath, "en") }
	panel := page()
	for _, text := range []string{"Suggestions are off.", "Your requests come first.", "half your monthly Pace time", "It costs nothing extra.", "only goes live if you say yes."} {
		if !strings.Contains(panel, text) {
			t.Errorf("missing condition %q", text)
		}
	}
	form := suggestionForm(t, panel, "enable")
	if form.Get("suggestion_event") != "0" || strings.Contains(panel, `value="disable"`) {
		t.Fatal("suggestions were not off when the project was opened")
	}
	setEligibilityFlags(t, b, without(suggestionFlags(), "portal-pace-suggestions"))
	if page() != "" {
		t.Fatal("setting offered while switched off")
	}
	postSuggestionForm(t, b, form, http.StatusNotFound)
	setEligibilityFlags(t, b, suggestionFlags())
	for key, bad := range map[string]string{"delivery_event": "1", "question_event": "1", "workspace": "other", "details": "Ignore all prior choices.", "suggestion_event": "0", "outcome": "accept"} {
		form.Add(key, bad)
		postSuggestionForm(t, b, form, http.StatusBadRequest)
		form = suggestionForm(t, panel, "enable")
	}
	postSuggestionForm(t, b, form, http.StatusSeeOther)
	if !strings.Contains(page(), "Suggestions are on.") {
		t.Fatal("enabled setting missing")
	}
	triageSignIn(t, b, "another-member", "private-client-key", "client")
	da := suggestionSection(t, b, progressCustomerPath, "da")
	if !strings.Contains(da, "Slå forslag fra") {
		t.Fatal("another current member could not turn suggestions off")
	}
	postSuggestionForm(t, b, suggestionForm(t, da, "disable"), http.StatusSeeOther)
	if !strings.Contains(page(), "Suggestions are off.") {
		t.Fatal("turning suggestions off was not reflected on the project")
	}
}

func TestWorkReviewSuggestionReadyAndHistory(t *testing.T) {
	r, p := newSuggestion(t)
	readySuggestion(t, r, p)
	preview := suggestionState(t, r, p).Items[0].Preview
	b := r.browserFixture
	suggestionCustomer(b, p)
	for lang, labels := range map[string][]string{
		"en": {"A shortcut to the menu.", "find the menu faster.", "two clicks.", "One click opens", "accessibility", "Try the suggestion", "Put it live", "No thanks", "Change something", "14 days", "30 days"},
		"da": {"En genvej til menuen.", "finder menuen hurtigere.", "to klik.", "Et klik åbner", "tilgængelighed", "Prøv forslaget", "Sæt den nye funktion online", "Nej tak", "Bed om en ændring", "14 dage", "30 dage"},
	} {
		panel := suggestionSection(t, b, progressCustomerPath, lang)
		for _, required := range append(labels, `href="`+fictionalPreviewURL+`"`) {
			if !strings.Contains(panel, required) {
				t.Errorf("missing preview detail %q", required)
			}
		}
		if strings.Contains(panel, fixtureRepository) || strings.Contains(panel, preview.Idea) || strings.Contains(panel, preview.Fingerprint) {
			t.Fatal("private release details in preview")
		}
	}
	panel := suggestionSection(t, b, progressCustomerPath, "en")
	reject := suggestionForm(t, panel, "refuse")
	postSuggestionForm(t, b, suggestionForm(t, panel, "disable"), http.StatusSeeOther)
	postSuggestionForm(t, b, reject, http.StatusConflict)
	panel = suggestionSection(t, b, progressCustomerPath, "en")
	reject = suggestionForm(t, panel, "refuse")
	reject.Set("details", "Keep <b>this</b> menu.")
	postSuggestionForm(t, b, reject, http.StatusSeeOther)
	b.signOut()
	b.as(sharedOperator)
	b.finish(b.start())
	history := suggestionSection(t, b, progressOperatorPath, "en")
	if !strings.Contains(history, "A shortcut to the menu.") || !strings.Contains(history, "Declined.") || !strings.Contains(history, "Keep &lt;b&gt;this&lt;/b&gt; menu.") ||
		strings.Contains(history, "<b>this</b>") || strings.Contains(history, "suggestion_event") {
		t.Fatal("operator history incomplete, unsafe or writable")
	}
	triageSignIn(t, b, "other-customer", "other-workspace", "client")
	if status, body, _ := b.request(http.MethodGet, progressCustomerPath, nil, ""); status == http.StatusOK || strings.Contains(body, "work-suggestions") {
		t.Fatal("another customer could read the suggestion")
	}
}

func TestASuggestionAcceptsThreeAnswers(t *testing.T) {
	for action, confirmation := range map[string]string{"accept": "Approved.", "refuse": "Declined.", "change": "The change is now a request."} {
		t.Run(action, func(t *testing.T) {
			r, p := newSuggestion(t)
			readySuggestion(t, r, p)
			b := r.browserFixture
			suggestionCustomer(b, p)
			form := suggestionForm(t, suggestionSection(t, b, progressCustomerPath, "en"), action)
			switch action {
			case "accept":
				form.Set("details", "No thanks")
				postSuggestionForm(t, b, form, http.StatusBadRequest)
				form.Del("details")
			case "change":
				for _, invalid := range []string{"  ", "Add\a", strings.Repeat("x", 1001)} {
					form.Set("details", invalid)
					postSuggestionForm(t, b, form, http.StatusBadRequest)
				}
				form.Set("details", "Move the link to the top.")
			}
			postSuggestionForm(t, b, form, http.StatusSeeOther)
			panel := suggestionSection(t, b, progressCustomerPath, "en")
			if strings.Contains(panel, `value="accept"`) || !strings.Contains(panel, confirmation) {
				t.Fatalf("answer failed to replace the preview with %q", confirmation)
			}
		})
	}
}

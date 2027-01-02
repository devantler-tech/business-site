package identity

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// progressChoiceForm is the form the operator fills in to publish or correct one status.
func progressChoiceForm(t *testing.T, b *browserFixture, stage projectProgressStage) url.Values {
	t.Helper()
	for _, choice := range strings.Split(mustPage(t, b, progressOperatorPath+"?lang=en"), `<details class="project-progress-choice" name="project-action">`)[1:] {
		if strings.Contains(choice, `name="stage" value="`+string(stage)+`"`) {
			return workNativeForm(t, choice, "progress")
		}
	}
	t.Fatalf("the operator cannot choose %s", stage)
	return nil
}

// TestTheCustomerSeesWhatTheProjectWaitsFor follows one project from a question to
// something to look at, with a correction that changes neither status nor email.
func TestTheCustomerSeesWhatTheProjectWaitsFor(t *testing.T) {
	b, m := progressMailFixture(t)
	customerPath := "/portal/requests/" + proposalRequestID
	publish := func(stage projectProgressStage, note, link string) {
		t.Helper()
		form := progressChoiceForm(t, b, stage)
		form.Set("note", note)
		form.Set("link", link)
		postProgressAction(t, b, "progress", form)
	}
	customerSees := func(lang string) string {
		t.Helper()
		b.signOut()
		b.as("consent-client")
		b.finish(b.start())
		body := mustPage(t, b, customerPath+"?lang="+lang)
		_, section, _ := strings.Cut(body, `id="project-progress"`)
		section, _, _ = strings.Cut(section, "</ol>")
		b.signOut()
		b.as("handoff-operator")
		b.finish(b.start())
		return section
	}

	publish(progressAwaitInput, "Which <b>opening hours</b> should we show?\r\nAnd on holidays?", "")
	seen := customerSees("da")
	if !strings.Contains(seen, "Vi afventer dit svar") ||
		!strings.Contains(seen, "Which &lt;b&gt;opening hours&lt;/b&gt; should we show?\nAnd on holidays?") {
		t.Fatalf("the customer cannot read what is missing: %s", seen)
	}
	stale := progressChoiceForm(t, b, progressAwaitInput)
	publish(progressAwaitInput, "Which opening hours should we show in July?", "")
	stale.Set("note", "Text from an older tab")
	if status, _, _ := b.request(http.MethodPost, progressOperatorPath+"/progress", stale, b.site.URL); status != http.StatusConflict {
		t.Fatalf("a correction from an older tab returned %d", status)
	}
	seen = customerSees("en")
	if !strings.Contains(seen, "in July?") || strings.Contains(seen, "holidays") || strings.Count(seen, "Waiting for your input") != 1 {
		t.Fatalf("the correction did not replace the text: %s", seen)
	}
	mails := progressMails(t, b, m)
	if len(mails) != 1 || strings.Contains(mails[0].Body, "opening hours") {
		t.Fatalf("a question and its correction gave %d emails, or one with the text in it", len(mails))
	}

	// The longest text and link still fit when the browser sends each byte as three.
	longLink := "https://preview.example.com/" + strings.Repeat("é", 986)
	publish(progressReadyReview, strings.Repeat("🌊", 1000), longLink)
	if seen = customerSees("da"); strings.Count(seen, "🌊") != 1000 {
		t.Fatalf("the longest message lost text: %d of 1000 characters", strings.Count(seen, "🌊"))
	}
	publish(progressReadyReview, "", "https://preview.example.com/shop?page=1&lang=da")
	seen = customerSees("da")
	if !strings.Contains(seen, `<a href="https://preview.example.com/shop?page=1&amp;lang=da" rel="noopener noreferrer">Åbn preview.example.com</a>`) {
		t.Fatalf("the customer cannot open what is ready: %s", seen)
	}
	operator := mustPage(t, b, progressOperatorPath+"?lang=en")
	if !strings.Contains(operator, "Save the correction") || !strings.Contains(operator, "https://preview.example.com/shop?page=1&amp;lang=da") {
		t.Fatal("the operator cannot correct the link")
	}
	var updates, notes int
	if err := b.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_project_progress),(SELECT count(*) FROM portal_project_progress_notes)`).Scan(&updates, &notes); err != nil || updates != 2 || notes != 4 {
		t.Fatalf("saved %d statuses and %d texts, want 2 and 4: %v", updates, notes, err)
	}

	b.signOut()
	triageSignIn(t, b, "other-progress-customer", "other-progress-workspace", "client")
	if status, body, _ := b.request(http.MethodGet, customerPath+"?lang=en", nil, ""); status != http.StatusNotFound || strings.Contains(body, "opening hours") {
		t.Fatal("another customer could read the text", status)
	}
}

// TestAStatusNeedsWhatTheCustomerNeeds refuses a status the customer cannot act on
// and an address that is not a plain https link.
func TestAStatusNeedsWhatTheCustomerNeeds(t *testing.T) {
	const link = "https://preview.example.com/"
	for _, tc := range []struct {
		name, stage, note, link string
		valid                   bool
	}{
		{"a question", "awaiting-input", "Which logo?", "", true},
		{"no question", "awaiting-input", " \r\n ", "", false},
		{"a question with a link field", "awaiting-input", "Which logo?", link, false},
		{"a question that is too long", "awaiting-input", strings.Repeat("a", 1001), "", false},
		{"a question at the limit", "awaiting-input", strings.Repeat("a\r\n", 500), "", true},
		{"a control character", "awaiting-input", "Which\x00logo?", "", false},
		{"a link", "ready-for-review", "", link, true},
		{"a link and a message", "ready-for-review", "Look at the start page.", link, true},
		{"no link", "ready-for-review", "Look at the start page.", "", false},
		{"an unencrypted link", "ready-for-review", "", "http://preview.example.com/", false},
		{"a script", "ready-for-review", "", "javascript:alert(1)", false},
		{"a link without a place", "ready-for-review", "", "https:///shop", false},
		{"a link with sign-in details", "ready-for-review", "", "https://user" + "@preview.example.com/", false},
		{"a link that is too long", "ready-for-review", "", link + strings.Repeat("a", 2000), false},
		{"work in progress", "in-progress", "", "", true},
		{"work in progress with a message", "in-progress", "We started.", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			form := url.Values{"progress_key": {secret()}, "expected_revision": {"0"}, "stage": {tc.stage}, "note": {tc.note}, "link": {tc.link}}
			if _, valid := parseProjectProgress(postedForm(t, form)); valid != tc.valid {
				t.Fatalf("valid = %t, want %t", valid, tc.valid)
			}
		})
	}
}

// postedForm is a request with the form as a browser sends it.
func postedForm(t *testing.T, form url.Values) *http.Request {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return r
}

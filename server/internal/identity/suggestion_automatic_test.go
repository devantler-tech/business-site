package identity

// cspell:words forslag genvej menuen offentliggjort automatisk fortryd ændringen opgave juridiske tekster
// cspell:words udsagn formularer åbningstider offentliggørelse slået fortrudt

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestWorkApprovalAutomaticPublishingConsent(t *testing.T) {
	r, p := newSuggestion(t)
	b := r.browserFixture
	setEligibilityFlags(t, b, automaticFlags())
	suggestionCustomer(b, p)
	page := func(lang string) string { return suggestionSection(t, b, progressCustomerPath, lang) }
	if strings.Contains(page("en"), "Automatic publishing") {
		t.Fatal("automatic publishing offered before suggestions")
	}
	postSuggestionForm(t, b, suggestionForm(t, page("en"), "enable"), http.StatusSeeOther)
	for lang, labels := range map[string][]string{
		"en": {"Automatic publishing is off.", "prices", "contact details", "opening hours", "legal text", "claims", "sign-in", "payments", "forms", "personal data", "removing", "Undo"},
		"da": {"Automatisk offentliggørelse er slået fra.", "priser", "kontaktoplysninger", "åbningstider", "juridiske tekster", "udsagn", "login", "betaling", "formularer", "personoplysninger", "fjerner", "Fortryd"},
	} {
		panel := page(lang)
		words := automaticWording(lang)
		if !strings.Contains(panel, words) || strings.Index(panel, words) >= strings.Index(panel, `value="automatic"`) {
			t.Fatal("grant offered without its explanation")
		}
		for _, label := range labels {
			if !strings.Contains(panel, label) {
				t.Errorf("missing condition %q", label)
			}
		}
		form := suggestionForm(t, panel, "automatic")
		if form.Get("details") != lang+":"+workProofDigest(words) {
			t.Fatal("consent does not bind the displayed wording")
		}
	}
	form := suggestionForm(t, page("da"), "automatic")
	setEligibilityFlags(t, b, suggestionFlags())
	if strings.Contains(page("en"), `value="automatic"`) {
		t.Fatal("grant offered when switched off")
	}
	postSuggestionForm(t, b, form, http.StatusForbidden)
	setEligibilityFlags(t, b, automaticFlags())
	form.Set("lang", "en")
	postSuggestionForm(t, b, form, http.StatusBadRequest)
	form.Set("lang", "da")
	form.Set("details", "da:"+workProofDigest("older wording"))
	postSuggestionForm(t, b, form, http.StatusBadRequest)
	postSuggestionForm(t, b, suggestionForm(t, page("da"), "automatic"), http.StatusSeeOther)
	var wording, who, lang string
	if err := r.pool.QueryRow(t.Context(), `SELECT wording,member::text,language FROM portal_suggestion_events
 WHERE state='auto-on' AND recorded_at IS NOT NULL`).Scan(&wording, &who, &lang); err != nil || who != p.membershipIncarnation || lang != "da" || wording != automaticWording(lang) {
		t.Fatal("missing record of who agreed, when and to which words", err)
	}
	if panel := page("en"); !strings.Contains(panel, "Automatic publishing is on.") || strings.Contains(panel, "only goes live if you say yes") {
		t.Fatal("enabled project still promises manual approval")
	}
	postSuggestionForm(t, b, suggestionForm(t, page("en"), "ask"), http.StatusSeeOther)
	if !strings.Contains(page("en"), "Automatic publishing is off.") {
		t.Fatal("turning automatic publishing off disabled all suggestions")
	}
}

func TestAnAutomaticPreviewWaitsForPermissionToEndBeforeAsking(t *testing.T) {
	r, p := newSuggestion(t)
	b := r.browserFixture
	m := mailFixture(t, b)
	enableAutomatic(t, r, p)
	automaticBuild(t, r, "menu")
	suggestionCustomer(b, p)
	page := func() string { return suggestionSection(t, b, progressCustomerPath, "en") }
	if panel := page(); !strings.Contains(panel, "before publishing it automatically") || strings.Contains(panel, "Put it live") {
		t.Fatal("automatic preview asks for another approval")
	}
	if len(deliverFixtureMail(t, b, m)) != 0 {
		t.Fatal("automatic preview sent a request for approval")
	}
	fixtureExec(t, r.owner, `UPDATE portal_work_notices SET queued_at=clock_timestamp()-interval '4 days' WHERE kind='suggestion'`)
	postSuggestionForm(t, b, suggestionForm(t, page(), "ask"), http.StatusSeeOther)
	if !strings.Contains(page(), "Put it live") {
		t.Fatal("the customer no longer has the option to answer")
	}
	if sent := deliverFixtureMail(t, b, m); len(sent) != 1 || !strings.HasPrefix(sent[0].ID, "suggestion-") {
		t.Fatal("the held email did not ask for approval after the choice changed")
	}
}

func TestWorkLeaseDeliveryAutomaticEmailAndUndo(t *testing.T) {
	for lang, phrase := range map[string][]string{
		"en": {"A suggestion went live automatically", "A shortcut to the menu.", "Undo", "An agent needs to undo the change."},
		"da": {"Et forslag er offentliggjort automatisk", "En genvej til menuen.", "Fortryd", "En agent skal fortryde ændringen."},
	} {
		t.Run(lang, func(t *testing.T) {
			r, p := newSuggestion(t)
			b := r.browserFixture
			m := mailFixture(t, b)
			fixtureExec(t, r.owner, `UPDATE portal_requests SET language=$1 WHERE id=$2`, lang, proposalRequestID)
			event := strconv.FormatInt(automaticSuggestion(t, r, p), 10)
			path := progressCustomerPath + "?lang=" + lang + "&change=" + event + "#undo"
			sent := deliverFixtureMail(t, b, m)
			if len(sent) != 1 || len(deliverFixtureMail(t, b, m)) != 1 || sent[0].Subject != phrase[0] || sent[0].To != "client@example.invalid" {
				t.Fatalf("expected one notice about the published change, got %d", len(sent))
			}
			for _, text := range []string{phrase[1], phrase[2], "https://bakery.example.invalid/menu", path} {
				if !strings.Contains(sent[0].Body, text) {
					t.Fatalf("missing email detail %q", text)
				}
			}
			if strings.Contains(sent[0].Body, fictionalPreviewURL) || strings.Contains(sent[0].Body, fixtureRepository) {
				t.Fatal("preview or repository leaked in the email")
			}
			suggestionCustomer(b, p)
			setEligibilityFlags(t, b, suggestionFlags())
			page := mustPage(t, b, path)
			if !strings.Contains(page, `id="undo"`) || !strings.Contains(page, phrase[2]) || suggestionState(t, r, p).Items[0].State != "live" {
				t.Fatal("opening the email did not preserve the published change and show Undo")
			}
			form := suggestionForm(t, page, "undo")
			if form.Get("details") != event {
				t.Fatal("Undo targets the wrong release")
			}
			form.Set("details", "0")
			postSuggestionForm(t, b, form, http.StatusBadRequest)
			form.Set("details", event)
			postSuggestionForm(t, b, form, http.StatusSeeOther)
			panel := suggestionSection(t, b, progressCustomerPath, lang)
			request := suggestionState(t, r, p).Items[0].URL
			if !opaqueRequestID.MatchString(request) || !strings.Contains(panel, phrase[3]) ||
				!strings.Contains(panel, "/requests/"+request+"?lang="+lang) || strings.Contains(panel, `value="undo"`) {
				t.Fatal("the customer cannot find the agent’s undo request")
			}
			// A pending retry from before the undo must no longer send a link.
			fixtureExec(t, r.owner, `UPDATE portal_work_notices SET state='queued',sent_at=NULL WHERE kind='automatic'`)
			if len(deliverFixtureMail(t, b, m)) != 1 {
				t.Fatal("a stale Undo link was sent after the request was opened")
			}
		})
	}
}

func TestASecondUndoExplainsWhyPublishingStopped(t *testing.T) {
	for lang, expected := range map[string]string{
		"en": "You’ve undone two suggestions in a row. We’ve turned automatic publishing off.",
		"da": "Du har fortrudt to forslag i træk. Vi har slået automatisk offentliggørelse fra.",
	} {
		page := requestPageData{
			pageData:    pageData{Lang: lang},
			Request:     projectRequest{ID: proposalRequestID},
			Suggestions: suggestionPanel{Owner: true, Paid: true, Enabled: true, AutoAvailable: true, AutoStopped: true},
		}
		var out strings.Builder
		if err := browserPage.ExecuteTemplate(&out, "work-suggestions", page); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), expected) || !strings.Contains(out.String(), `value="automatic"`) || strings.Contains(out.String(), `value="ask"`) {
			t.Fatalf("the second undo was not explained in %s", lang)
		}
	}
}

package identity

// cspell:words fiktiv holde kunderne udbyder virke

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestExistingProjectAnswersFitInARequest(t *testing.T) {
	for _, lang := range []string{"en", "da"} {
		d := existingProject{Product: "app", Title: "Fictional", Current: strings.Repeat("å", existingProjectCurrentLimit), Keep: strings.Repeat("å", existingProjectKeepLimit)}.request(lang)
		if issue := requestTextIssue(d.Brief, 1200, true); issue != "" {
			t.Fatalf("the longest %s answers give a request of %d characters: %s", lang, utf8.RuneCountInString(d.Brief), issue)
		}
	}
}

// A sign-in that ended loses neither answer, and one that is replaced while the form is
// being sent is noticed, as with the ordinary request.
func TestExistingProjectFormIsTreatedLikeARequest(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, existingProjectPath, nil)
	r.Header.Set("Origin", "https://portal.example")
	r.PostForm = url.Values{"title": {"Fictional"}, "current": {"booking.example"}, "keep": {"The contact form"}, "product": {"app"}}
	if texts := (&browser{origin: "https://portal.example"}).unsentTexts(r); !slices.Equal(texts, []string{"Fictional", "booking.example", "The contact form"}) {
		t.Fatalf("the page after a refusal gives back %q", texts)
	}
	if !proposalDecisionRequest(r) {
		t.Fatal("the session is not captured before the form waits for a switch")
	}
}

func TestExistingProjectRequest(t *testing.T) {
	browser, _ := clientRequestForm(t)
	flags := []string{"portal-identity", "portal-requests", "portal-hosting-intake"}
	action := existingProjectPath + "?lang=da"
	count := func() (requests int) {
		t.Helper()
		if err := browser.pool.QueryRow(t.Context(), "SELECT count(*) FROM portal_requests").Scan(&requests); err != nil {
			t.Fatal(err)
		}
		return requests
	}

	if status, _, _ := browser.request(http.MethodGet, action, nil, ""); status != http.StatusNotFound {
		t.Fatalf("the default-off form returned %d", status)
	}
	setFixturePortalFlags(t, browser, flags, []any{true, true, true})
	if !strings.Contains(mustPage(t, browser, "/portal/requests/new?lang=da"), `/portal/requests/existing?lang=da`) {
		t.Fatal("the new request page does not link to the form")
	}

	form := workNativeForm(t, mustPage(t, browser, action), `existing\?lang=da`)
	form.Set("product", "app")
	form.Set("title", "Fiktiv booking")
	form.Set("current", "https://booking.example, hos en anden udbyder")
	form.Set("keep", "Mail til kunderne.\r\nBetaling med kort.")

	for field, value := range map[string]string{"product": "other", "title": " ", "current": strings.Repeat("x", 201), "keep": strings.Repeat("x", 801), "submission_key": "short", "owner": "client-b"} {
		wrong := url.Values{}
		for name, values := range form {
			wrong[name] = values
		}
		wrong.Set(field, value)
		status, page, _ := browser.request(http.MethodPost, action, wrong, browser.site.URL)
		if status != http.StatusBadRequest || !strings.Contains(page, "Forespørgslen blev ikke sendt") {
			t.Fatalf("a wrong %s returned %d", field, status)
		}
		if field == "current" && !strings.Contains(page, "Betaling med kort.") {
			t.Fatal("a refused form lost another answer")
		}
	}
	if count() != 0 {
		t.Fatal("a refused form was saved")
	}

	setFixturePortalFlags(t, browser, flags, []any{true, true, false})
	late := existingProject{Key: secret(), Product: "app", Title: "Late", Current: "booking.example", Keep: "The contact form"}.request("da")
	p := Principal{issuer: browser.f.issuer, subject: "client-a", audience: "portal-fixture", expires: time.Now().Add(time.Hour)}
	if _, err := browser.svc.persistRequest(t.Context(), p, late, nil); !errors.Is(err, ErrDenied) || count() != 0 {
		t.Fatalf("a form that was sent while the switch closed was saved: %v", err)
	}
	setFixturePortalFlags(t, browser, flags, []any{true, true, true})

	for range 2 {
		if status, _, header := browser.request(http.MethodPost, action, form, browser.site.URL); status != http.StatusSeeOther || !strings.HasSuffix(header.Get("Location"), "?lang=da") {
			t.Fatalf("the request returned %d", status)
		}
	}
	var product, title, brief, hosting, language string
	if err := browser.pool.QueryRow(t.Context(), "SELECT product,title,brief,request_hosting,language FROM portal_requests").Scan(&product, &title, &brief, &hosting, &language); err != nil {
		t.Fatal(err)
	}
	want := "Jeg har allerede projektet og vil gerne have, at I hoster det.\n\nDet kører her i dag:\nhttps://booking.example, hos en anden udbyder\n\nDet her må ikke holde op med at virke:\nMail til kunderne.\nBetaling med kort."
	if count() != 1 || product != "app" || title != "Fiktiv booking" || brief != want || hosting != "include" || language != "da" {
		t.Fatalf("saved %q, %q, %q, %q, %q", product, title, brief, hosting, language)
	}

	setFixturePortalFlags(t, browser, flags, []any{true, true, false})
	if status, _, _ := browser.request(http.MethodPost, action, form, browser.site.URL); status != http.StatusNotFound {
		t.Fatalf("the closed form returned %d", status)
	}
}

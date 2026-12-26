package identity

import (
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// signInWith starts a sign-in as a browser with languages does, finishes it and
// returns where the portal sends the customer.
func (b *browserFixture) signInWith(path, languages string) string {
	b.t.Helper()
	status, _, headers := b.navigate(b.t, http.MethodGet, path, nil, languages)
	if status != http.StatusSeeOther {
		b.t.Fatalf("login start status=%d", status)
	}
	status, _, headers = b.request("GET", b.authorize(headers.Get("Location")), nil, "")
	if status != http.StatusSeeOther {
		b.t.Fatalf("callback status=%d", status)
	}
	return headers.Get("Location")
}

// TestSignInFollowsTheBrowserLanguage: an invited customer reaches the portal
// without choosing a language, so their browser decides. A choice always wins.
func TestSignInFollowsTheBrowserLanguage(t *testing.T) {
	for _, tc := range []struct{ name, path, languages, want string }{
		{"Danish browser", "/portal/sign-in", "da-DK,da;q=0.9,en;q=0.8", "/portal/?lang=da"},
		{"English browser", "/portal/sign-in", "en-IE,en;q=0.9,da;q=0.8", "/portal/?lang=en"},
		{"English chosen in a Danish browser", "/portal/sign-in?lang=en", "da-DK", "/portal/?lang=en"},
		{"Danish chosen in an English browser", "/portal/sign-in?lang=da", "en-GB", "/portal/?lang=da"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newBrowserFixture(t)
			b.invite("client-a", "client-a", "client")
			if got := b.signInWith(tc.path, tc.languages); got != tc.want {
				t.Fatalf("landed on %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSavingContactDetailsSaysSo(t *testing.T) {
	b := newBrowserFixture(t)
	b.finish(b.startInvited("client-a", "client-a", "client"))
	const saved = "Your contact details are saved."
	if _, body, _ := b.request("GET", "/portal/contact?lang=en&saved=1", nil, ""); strings.Contains(body, saved) {
		t.Fatal("details that were never saved are reported as saved")
	}
	form := contactForm(b.csrf("/portal/contact?lang=en"), "0", "A Client", "a@example.invalid", "")
	status, _, headers := b.request("POST", "/portal/contact", form, b.site.URL)
	if status != http.StatusSeeOther {
		t.Fatalf("contact save=%d", status)
	}
	if _, body, _ := b.request("GET", headers.Get("Location"), nil, ""); !strings.Contains(body, `role="status">`+saved) {
		t.Fatal("the customer is not told that the details are saved")
	}
	if _, body, _ := b.request("GET", "/portal/contact?lang=da&saved=1", nil, ""); !strings.Contains(body, "Dine kontaktoplysninger er gemt.") {
		t.Fatal("the Danish confirmation is missing")
	}
	if _, body, _ := b.request("GET", "/portal/contact?lang=en", nil, ""); strings.Contains(body, saved) {
		t.Fatal("an ordinary visit repeats the confirmation")
	}
}

// TestChosenLanguageSurvivesASignInThatFails: someone who chose English keeps it
// in a Danish browser when the sign-in is refused or its return address is broken.
func TestChosenLanguageSurvivesASignInThatFails(t *testing.T) {
	b := newBrowserFixture(t)
	danishBrowser := func(path string) (int, string, http.Header) {
		t.Helper()
		return b.navigate(t, http.MethodGet, path, nil, "da-DK")
	}
	if status, _, _ := danishBrowser("/portal/sign-in?lang=en"); status != http.StatusSeeOther {
		t.Fatal("sign-in did not start", status)
	}
	if status, body, _ := danishBrowser("/portal/callback?code=x"); status != http.StatusBadRequest || !strings.Contains(body, `<html lang="en"`) {
		t.Fatal("the broken return switched language", status)
	}
	// An invitation is missing, so the refusal returns to a fresh sign-in.
	for range refusalLimit - 1 {
		status, _, headers := danishBrowser("/portal/signed-out")
		if status != http.StatusSeeOther {
			t.Fatal("the fresh sign-in did not start", status)
		}
		if status, _, _ := b.request("GET", b.authorize(headers.Get("Location")), nil, ""); status != http.StatusSeeOther {
			t.Fatal("the uninvited sign-in was not refused", status)
		}
	}
	_, _, headers := danishBrowser("/portal/signed-out")
	status, body, _ := b.request("GET", b.authorize(headers.Get("Location")), nil, "")
	if status != http.StatusForbidden || !strings.Contains(body, `<html lang="en"`) {
		t.Fatal("the refusal switched language", status)
	}
}

// TestRefusedFormGivesTheTextBack: a sign-in lasts 30 minutes. A request written
// for longer than that is refused, but its text is not lost.
func TestRefusedFormGivesTheTextBack(t *testing.T) {
	b, _ := orderableFixture(t)
	const brief = "Quarter of an hour's work <b>&</b> more"
	form := url.Values{"csrf_token": {b.csrf("/portal/requests/new?lang=en")}, "lang": {"en"}, "title": {"Our new website"}, "brief": {brief}}
	if _, err := b.pool.Exec(b.f.ctx, `UPDATE portal_sessions SET expiry=now()-interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, origin string
		returned     bool
	}{
		{"own page", b.site.URL, true},
		{"another site", "https://attacker.example.invalid", false},
		{"unknown origin", "", false},
	} {
		status, page, _ := b.request(http.MethodPost, "/portal/requests", form, tc.origin)
		if status != http.StatusForbidden {
			t.Fatal(tc.name, status)
		}
		expectRefusal(t, tc.name, page, formRefused, "en", "/portal/")
		if strings.Contains(page, "Our new website") != tc.returned || strings.Contains(page, html.EscapeString(brief)) != tc.returned {
			t.Fatalf("%s: the text came back: %t", tc.name, !tc.returned)
		}
		if strings.Contains(page, "<b>") {
			t.Fatal("the text was not escaped")
		}
	}
	// A real browser has also dropped its cookies by then.
	b.client.Jar = nil
	status, page, _ := b.request(http.MethodPost, "/portal/requests", form, b.site.URL)
	if status != http.StatusForbidden || !strings.Contains(page, html.EscapeString(brief)) {
		t.Fatal("the text was lost with the cookies", status)
	}
	// An operator form reuses the field names for codes, so it returns nothing.
	status, page, _ = b.request(http.MethodPost, "/portal/operator/requests/"+proposalRequestID+"/pace-pause", form, b.site.URL)
	if status != http.StatusForbidden || strings.Contains(page, "Our new website") {
		t.Fatal("an operator form returned its text", status)
	}
}

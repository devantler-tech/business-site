package identity

import (
	"html"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// signInWith starts a sign-in as a browser with languages does, finishes it and
// returns where the portal sends the customer.
func (b *browserFixture) signInWith(path, languages string) string {
	b.t.Helper()
	r, err := http.NewRequestWithContext(b.t.Context(), http.MethodGet, b.site.URL+path, nil)
	if err != nil {
		b.t.Fatal(err)
	}
	r.Header.Set("Accept-Language", languages)
	res, err := b.client.Do(r)
	if err != nil {
		b.t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusSeeOther {
		b.t.Fatalf("login start status=%d", res.StatusCode)
	}
	status, _, headers := b.request("GET", b.authorize(res.Header.Get("Location")), nil, "")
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
	danishBrowser := func(b *browserFixture, path string) (*http.Response, string) {
		t.Helper()
		r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, b.site.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Accept-Language", "da-DK")
		res, err := b.client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res, string(body)
	}
	b := newBrowserFixture(t)
	if res, _ := danishBrowser(b, "/portal/sign-in?lang=en"); res.StatusCode != http.StatusSeeOther {
		t.Fatal("sign-in did not start", res.StatusCode)
	}
	if res, body := danishBrowser(b, "/portal/callback?code=x"); res.StatusCode != http.StatusBadRequest || !strings.Contains(body, `<html lang="en"`) {
		t.Fatal("the broken return switched language", res.StatusCode)
	}
	// An invitation is missing, so the refusal returns to a fresh sign-in.
	for range refusalLimit - 1 {
		res, _ := danishBrowser(b, "/portal/signed-out")
		if res.StatusCode != http.StatusSeeOther {
			t.Fatal("the fresh sign-in did not start", res.StatusCode)
		}
		if status, _, _ := b.request("GET", b.authorize(res.Header.Get("Location")), nil, ""); status != http.StatusSeeOther {
			t.Fatal("the uninvited sign-in was not refused", status)
		}
	}
	res, _ := danishBrowser(b, "/portal/signed-out")
	status, body, _ := b.request("GET", b.authorize(res.Header.Get("Location")), nil, "")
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
}

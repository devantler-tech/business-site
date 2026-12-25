package identity

import (
	"net/http"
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

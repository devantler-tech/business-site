package identity

// cspell:words fornavn efternavn fyldt

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
)

const signUpAddress = "ada@example.test"

// signUpFixture is a portal where a visitor can ask for an account. The directory
// answers with the given accounts for every search.
func signUpFixture(t *testing.T, search func() ([]customeridentity.Account, bool, error)) *browserFixture {
	t.Helper()
	b := newBrowserFixture(t)
	wait := signUpMinimumTime
	signUpMinimumTime = 0
	t.Cleanup(func() { signUpMinimumTime = wait })
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-sign-up"}, []any{true, true})
	mailFixture(t, b)
	if err := b.svc.LinkCustomerDirectory(&signUpDirectory{accounts: map[string]string{}, auditNameDirectory: auditNameDirectory{search: func(context.Context, string, uint64) ([]customeridentity.Account, bool, error) {
		return search()
	}}}); err != nil {
		t.Fatal(err)
	}
	return b
}

func noAccounts() ([]customeridentity.Account, bool, error) { return nil, false, nil }

// signUpValues opens the form and fills it in.
func signUpValues(b *browserFixture, lang, email string) url.Values {
	return url.Values{"csrf_token": {b.csrf(signUpPath + "?lang=" + lang)}, "lang": {lang}, "first_name": {"Ada"}, "last_name": {"Example"},
		"email": {email}, "website": {""}}
}

func askForAccount(t *testing.T, b *browserFixture, lang, email string) string {
	t.Helper()
	status, page, _ := b.request(http.MethodPost, signUpPath, signUpValues(b, lang, email), b.site.URL)
	if status != http.StatusOK || !strings.Contains(page, signUpTitles["asked"][map[string]int{"en": 0, "da": 1}[lang]]) {
		t.Fatalf("the request was not taken: %d", status)
	}
	return page
}

func signUpCount(t *testing.T, b *browserFixture, where string) (count int) {
	t.Helper()
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_sign_up_requests WHERE `+where).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

// signUpLink returns the path and the code of the link in an email.
func signUpLink(t *testing.T, body string) (path, code string) {
	t.Helper()
	match := regexp.MustCompile(`/portal(/sign-up/confirm\?lang=(?:en|da)&code=([A-Z2-7]{26}))`).FindStringSubmatch(body)
	if match == nil {
		t.Fatal("the email has no confirmation link")
	}
	return internalRoot + match[1], match[2]
}

func TestSignUpIsAbsentUntilItIsReady(t *testing.T) {
	b := signUpFixture(t, noAccounts)
	form := signUpValues(b, "en", signUpAddress)
	setFixturePortalFlags(t, b, []string{"portal-identity"}, []any{true})
	for _, path := range []string{signUpPath, signUpConfirmPath} {
		if status, _, _ := b.request(http.MethodGet, path, nil, ""); status != http.StatusNotFound {
			t.Errorf("GET %s: %d", path, status)
		}
		if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusNotFound {
			t.Errorf("POST %s: %d", path, status)
		}
	}
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-sign-up"}, []any{true, true})
	b.svc.customers = nil
	if status, _, _ := b.request(http.MethodGet, signUpPath, nil, ""); status != http.StatusNotFound {
		t.Errorf("shown without a customer directory: %d", status)
	}
	if signUpCount(t, b, "true") != 0 {
		t.Error("a request was stored")
	}
}

func TestSignUpNamesTheFieldsToCorrect(t *testing.T) {
	b := signUpFixture(t, noAccounts)
	for lang, want := range map[string][2]string{
		"en": {"Enter your first name", "Enter your last name"},
		"da": {"Skriv dit fornavn", "Skriv dit efternavn"},
	} {
		form := signUpValues(b, lang, "ada@")
		form.Set("first_name", " ")
		form.Set("last_name", strings.Repeat("x", 101))
		status, page, _ := b.request(http.MethodPost, signUpPath, form, b.site.URL)
		if status != http.StatusBadRequest || strings.Count(page, `aria-invalid="true"`) != 3 || !strings.Contains(page, want[0]) ||
			!strings.Contains(page, want[1]) || !strings.Contains(page, `value="ada@"`) {
			t.Errorf("%s: the page does not say what to correct: %d", lang, status)
		}
	}
	if signUpCount(t, b, "true") != 0 {
		t.Error("an incomplete request was stored")
	}
}

func TestSignUpRefusesProgramsAndFloods(t *testing.T) {
	b := signUpFixture(t, noAccounts)
	refused := func(form url.Values) bool {
		status, page, _ := b.request(http.MethodPost, signUpPath, form, b.site.URL)
		return status == http.StatusBadRequest && strings.Contains(page, "The form was not sent") && strings.Contains(page, signUpAddress)
	}
	form := signUpValues(b, "en", signUpAddress)
	form.Set("website", "https://spam.example.invalid")
	if !refused(form) {
		t.Error("the hidden field was accepted")
	}
	form.Set("website", "")
	signUpMinimumTime = time.Minute
	if !refused(form) {
		t.Error("the form was accepted at once")
	}
	signUpMinimumTime = 0
	if status, _, _ := b.request(http.MethodPost, signUpPath, form, "https://other.example.invalid"); status != http.StatusForbidden {
		t.Errorf("another site could send the form: %d", status)
	}
	form.Set("csrf_token", "expired")
	status, page, _ := b.request(http.MethodPost, signUpPath, form, b.site.URL)
	if status != http.StatusForbidden {
		t.Fatal("expired form", status)
	}
	expectRefusal(t, "sign-up", page, formRefused, "en", signUpPath)
	if signUpCount(t, b, "true") != 0 {
		t.Fatal("a refused request was stored")
	}

	limited := func(email string) bool {
		status, page, _ := b.request(http.MethodPost, signUpPath, signUpValues(b, "en", email), b.site.URL)
		return status == http.StatusTooManyRequests && strings.Contains(page, "ned@devantler.tech")
	}
	for range signUpsPerAddress {
		askForAccount(t, b, "en", signUpAddress)
	}
	if !limited(strings.ToUpper(signUpAddress)) {
		t.Error("one address can ask without end")
	}
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_sign_up_requests(id,language,first_name,last_name,email)
 SELECT 'ABCDEFGHIJKLMNOPQRSTUVWX'||chr(65+n/26)||chr(65+n%26),'en','Ada','Example','a'||n||'@example.test' FROM generate_series(1,$1) n`, signUpsInAll-signUpsPerAddress-1)
	askForAccount(t, b, "en", "last@example.test")
	if !limited("one-more@example.test") {
		t.Error("the total has no limit")
	}
	fixtureExec(t, migrationDB(t), `UPDATE portal_sign_up_requests SET asked_at=asked_at-interval '24 hours'`)
	askForAccount(t, b, "en", signUpAddress)
}

func TestSignUpConfirmsTheAddress(t *testing.T) {
	b := signUpFixture(t, noAccounts)
	for _, lang := range []string{"en", "da"} {
		m := &fakeMailer{}
		askForAccount(t, b, lang, lang+"-"+signUpAddress)
		sent := deliverFixtureMail(t, b, m)
		if len(sent) != 1 || sent[0].To != lang+"-"+signUpAddress || strings.Contains(sent[0].Subject+sent[0].Body, "Ada Example") {
			t.Fatalf("%s: wrong confirmation email: %d", lang, len(sent))
		}
		if len(deliverFixtureMail(t, b, m)) != 1 {
			t.Fatal("the email was sent twice")
		}
		path, code := signUpLink(t, sent[0].Body)
		var stored int
		if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_sign_up_requests r WHERE code_digest=$1 AND strpos(r::text,$2)=0`,
			digest(code), code).Scan(&stored); err != nil || stored != 1 {
			t.Fatalf("the store should hold only the digest of the code: %d %v", stored, err)
		}
		// A mail scanner opens the link. Only the button confirms.
		status, page, _ := b.request(http.MethodGet, path, nil, "")
		if status != http.StatusOK || signUpCount(t, b, "confirmed_at IS NOT NULL AND language='"+lang+"'") != 0 {
			t.Fatalf("%s: opening the link changed something: %d", lang, status)
		}
		form := url.Values{"csrf_token": {hostingFormField(t, page, "csrf_token")}, "lang": {lang}, "code": {hostingFormField(t, page, "code")}}
		for range 2 {
			status, page, _ = b.request(http.MethodPost, signUpConfirmPath, form, b.site.URL)
			if status != http.StatusOK || !strings.Contains(page, signUpTitles["ready"][map[string]int{"en": 0, "da": 1}[lang]]) {
				t.Fatalf("%s: the address was not confirmed: %d", lang, status)
			}
		}
		if signUpCount(t, b, "confirmed_at IS NOT NULL AND language='"+lang+"'") != 1 {
			t.Fatalf("%s: the confirmation was not stored", lang)
		}
		fixtureExec(t, migrationDB(t), `UPDATE portal_sign_up_requests SET asked_at=asked_at-interval '24 hours'`)
		for _, old := range []string{path, signUpConfirmPath + "?code=" + secret(), signUpConfirmPath + "?code=wrong", signUpConfirmPath} {
			if status, page, _ := b.request(http.MethodGet, old, nil, ""); status != http.StatusGone || !strings.Contains(page, `href="/portal/sign-up?lang=`) {
				t.Errorf("%s: an unusable link got %d", lang, status)
			}
		}
		if status, _, _ := b.request(http.MethodPost, signUpConfirmPath, form, b.site.URL); status != http.StatusGone {
			t.Errorf("%s: an old code still confirms: %d", lang, status)
		}
	}
}

func TestSignUpNeverShowsWhoHasAnAccount(t *testing.T) {
	const known = "known@example.test"
	fail := false
	b := signUpFixture(t, func() ([]customeridentity.Account, bool, error) {
		if fail {
			return nil, false, errors.New("the directory is away")
		}
		return []customeridentity.Account{{Profile: customeridentity.Profile{Email: strings.ToUpper(known)}}, {Profile: customeridentity.Profile{Email: "un" + known}}}, false, nil
	})
	token := regexp.MustCompile(`name="csrf_token" value="[^"]*"`)
	if token.ReplaceAllString(askForAccount(t, b, "en", known), "") != token.ReplaceAllString(askForAccount(t, b, "en", signUpAddress), "") {
		t.Error("the page tells whether an address has an account")
	}
	sent := deliverFixtureMail(t, b, &fakeMailer{})
	if len(sent) != 2 {
		t.Fatalf("each address should get one email, got %d", len(sent))
	}
	for _, message := range sent {
		if strings.Contains(message.Body, "/sign-in?lang=en") != (message.To == known) || strings.Contains(message.Body, "&code=") == (message.To == known) {
			t.Errorf("%s got the wrong email", message.To)
		}
	}

	fail = true
	askForAccount(t, b, "da", known)
	m := &fakeMailer{}
	if err := b.svc.EnableMail(m); err != nil {
		t.Fatal(err)
	}
	if err := b.svc.SendQueuedMail(t.Context()); !errors.Is(err, errAccountLookup) || len(m.messages()) != 0 {
		t.Fatalf("an email was sent without knowing whether there is an account: %v", err)
	}
	fail = false
	fixtureExec(t, migrationDB(t), `UPDATE portal_sign_up_requests SET retry_at=clock_timestamp()`)
	m.fail = true
	if err := b.svc.SendQueuedMail(t.Context()); !errors.Is(err, errSignUpMailRetry) {
		t.Fatalf("a failed email is not reported: %v", err)
	}
	fixtureExec(t, migrationDB(t), `UPDATE portal_sign_up_requests SET retry_at=clock_timestamp()`)
	m.fail = false
	if sent := deliverFixtureMail(t, b, m); len(sent) != 1 || sent[0].To != known {
		t.Fatalf("the email was not tried again: %d", len(sent))
	}
}

func TestSignUpsAreDeletedAfterADay(t *testing.T) {
	b := signUpFixture(t, noAccounts)
	migrator := migrationDB(t)
	for name, clean := range map[string]func() error{
		// The worker deletes also when nobody can sign up.
		"mail worker": func() error {
			setFixturePortalFlags(t, b, []string{"portal-identity"}, []any{true})
			return b.svc.SendQueuedMail(t.Context())
		},
		"purge": func() error {
			_, err := PurgeExpiredClients(t.Context(), migrator, time.Now())
			return err
		},
	} {
		setFixturePortalFlags(t, b, []string{"portal-identity", "portal-sign-up"}, []any{true, true})
		askForAccount(t, b, "en", "old@example.test")
		fixtureExec(t, migrator, `UPDATE portal_sign_up_requests SET asked_at=asked_at-interval '24 hours'`)
		askForAccount(t, b, "en", "new@example.test")
		if err := clean(); err != nil {
			t.Fatal(name, err)
		}
		if signUpCount(t, b, "email='old@example.test'") != 0 || signUpCount(t, b, "email='new@example.test'") != 1 {
			t.Errorf("%s: the wrong requests are left", name)
		}
		fixtureExec(t, migrator, `DELETE FROM portal_sign_up_requests`)
	}
}

func TestSignUpSaysWhoCanHaveAnAccount(t *testing.T) {
	b := signUpFixture(t, noAccounts)
	for lang, who := range map[string]string{"en": "18 or older", "da": "fyldt 18 år"} {
		status, page, _ := b.request(http.MethodGet, signUpPath+"?lang="+lang, nil, "")
		if status != http.StatusOK || !strings.Contains(page, who) || !strings.Contains(page, "privacy/") || !strings.Contains(page, "terms/") {
			t.Errorf("%s: the page does not say who can have an account, or link the texts: %d", lang, status)
		}
		// Nobody has to agree to marketing or state an age, and no box is ticked beforehand.
		if strings.Contains(page, "checkbox") || strings.Contains(page, `type="date"`) || strings.Contains(page, `type="number"`) {
			t.Errorf("%s: the form asks for more than it needs", lang)
		}
	}
}

func TestRefusedSignInFollowsSignUp(t *testing.T) {
	b := signUpFixture(t, noAccounts)
	portal := &browser{foundation: b.svc}
	for _, open := range []bool{true, false} {
		setFixturePortalFlags(t, b, []string{"portal-identity", "portal-sign-up"}, []any{true, open})
		for lang, only := range map[string]string{"en": "invitation-only", "da": "kræver en invitation"} {
			for _, kind := range []string{"error", "no-access"} {
				r := httptest.NewRequest(http.MethodGet, "/portal/sign-in?lang="+lang, nil)
				w := httptest.NewRecorder()
				portal.renderPortalPage(w, http.StatusForbidden, portal.data(r, kind, "", "token"))
				if page := w.Body.String(); strings.Contains(page, only) == open || !strings.Contains(page, "Devantler Tech") {
					t.Errorf("%s %s with sign-up open=%t: the page names the wrong way in", lang, kind, open)
				}
			}
		}
	}
}

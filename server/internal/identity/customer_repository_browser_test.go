package identity

// cspell:words nummer

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alexedwards/scs/v2"
	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"

	"github.com/devantler-tech/business-site/server/internal/repository"
)

// fakeRepositories is our GitHub App with one made-up customer.
type fakeRepositories struct {
	account    int64
	accountErr error
	choices    []repository.Choice
	choicesErr error
	names      map[int64]string
	asked      []string // the codes that were sent on
	during     func()   // runs while GitHub answers
	naming     func()   // runs while GitHub tells the names

	settings      []byte
	settingsFound bool
	settingsErr   error
	settingsAsked []repository.Connection

	metadata func(context.Context, repository.Connection) (repository.Metadata, error)
	// notInstalled is an account without our App.
	notInstalled bool
	confirming   func() // runs while GitHub confirms the choices
}

func (*fakeRepositories) AppID() int64 { return 5 }

func (*fakeRepositories) InstallPage(value string) string {
	return "https://github.example.invalid/apps/made-up/installations/new?state=" + url.QueryEscape(value)
}

func (*fakeRepositories) SignInPage(value string) string {
	return "https://github.example.invalid/login/oauth/authorize?state=" + url.QueryEscape(value)
}

func (f *fakeRepositories) AllChoices(_ context.Context, code string, person int64) ([]repository.Choice, error) {
	if f.confirming != nil {
		f.confirming()
	}
	f.asked = append(f.asked, "all "+code)
	if f.notInstalled {
		return nil, repository.StepNotInstalled
	}
	if person != f.account {
		return nil, repository.StepPerson
	}
	return f.choices, f.choicesErr
}

func (f *fakeRepositories) Account(context.Context, string) (int64, error) {
	if f.during != nil {
		f.during()
	}
	return f.account, f.accountErr
}

func (*fakeRepositories) Message(body io.Reader, headers http.Header) (repository.InstallationWebhook, error) {
	return repository.ReadInstallationWebhook(body, headers, []byte(madeUpWebhookSecret))
}

func (f *fakeRepositories) Choices(_ context.Context, code string, person, installation int64) ([]repository.Choice, error) {
	if f.confirming != nil {
		f.confirming()
	}
	f.asked = append(f.asked, code)
	if person != f.account || installation != 17 {
		return nil, repository.StepPerson
	}
	return f.choices, f.choicesErr
}

func (f *fakeRepositories) Names(_ context.Context, _, _ int64, wanted []int64) (map[int64]string, error) {
	if f.naming != nil {
		f.naming()
	}
	if f.names == nil {
		return nil, repository.StepToken
	}
	names := map[int64]string{}
	for _, id := range wanted {
		names[id] = f.names[id]
	}
	return names, nil
}

func (f *fakeRepositories) Settings(_ context.Context, connected repository.Connection) ([]byte, bool, error) {
	f.settingsAsked = append(f.settingsAsked, connected)
	return f.settings, f.settingsFound, f.settingsErr
}

func (f *fakeRepositories) Metadata(ctx context.Context, connected repository.Connection) (repository.Metadata, error) {
	if f.metadata == nil {
		return repository.Metadata{}, repository.StepToken
	}
	return f.metadata(ctx, connected)
}

var repositoryFlags = []string{"portal-identity", "portal-repositories"}

func repositoriesFixture(t *testing.T) (*browserFixture, *fakeRepositories) {
	t.Helper()
	b := newBrowserFixture(t)
	b.subject = "ada"
	fake := &fakeRepositories{account: 812, names: map[int64]string{31: "ada/shop", 32: "ada/blog"}, choices: []repository.Choice{
		{Connection: repository.Connection{Installation: 17, Owner: 42, ID: 31}, FullName: "ada/shop", Private: true},
		{Connection: repository.Connection{Installation: 17, Owner: 42, ID: 32}, FullName: "ada/blog"},
	}}
	if err := b.svc.LinkCustomerRepositories(fake); err != nil {
		t.Fatal(err)
	}
	setFixturePortalFlags(t, b, repositoryFlags, []any{true, true})
	b.finish(b.startInvited("ada", "client-ada", "client"))
	return b, fake
}

func (b *browserFixture) postRepositories(path string, form url.Values) (int, string, http.Header) {
	b.t.Helper()
	form.Set("lang", "en")
	form.Set("csrf_token", b.csrf(repositoriesPath+"?lang=en"))
	return b.request(http.MethodPost, path, form, b.site.URL)
}

// visitGitHub gives our App access on GitHub, and returns the address that GitHub opens afterwards.
func visitGitHub(t *testing.T, b *browserFixture) url.Values {
	t.Helper()
	status, body, headers := b.postRepositories(repositoriesPath+"/install", url.Values{})
	if status != http.StatusOK || headers.Get("Location") != "" {
		t.Fatalf("the button answered %d", status)
	}
	return url.Values{"state": {leftFor(t, body, "/apps/made-up/installations/new")}, "code": {"one-time-code"}, "installation_id": {"17"}, "setup_action": {"install"}}
}

// signInAtGitHub is the way for somebody whose account may already have our App.
func signInAtGitHub(t *testing.T, b *browserFixture) url.Values {
	t.Helper()
	status, body, _ := b.postRepositories(repositoriesPath+"/connect", url.Values{})
	if status != http.StatusOK {
		t.Fatalf("the button answered %d", status)
	}
	return url.Values{"state": {leftFor(t, body, "/login/oauth/authorize")}, "code": {"one-time-code"}}
}

// leftFor checks where the page sends the person, and returns the one-time value.
func leftFor(t *testing.T, body, path string) string {
	t.Helper()
	address, err := url.Parse(brokerHandoffAddress(t, body))
	if err != nil || address.Host != "github.example.invalid" || address.Path != path || brokerHandoffRefreshAddress(t, body) != address.String() {
		t.Fatalf("the button leads to %v: %v", address, err)
	}
	return address.Query().Get("state")
}

func comeBack(b *browserFixture, answer url.Values) (int, string, http.Header) {
	return b.request(http.MethodGet, repositoriesPath+"/return?"+answer.Encode(), nil, "")
}

func TestACustomerConnectsARepository(t *testing.T) {
	b, fake := repositoriesFixture(t)
	if page := mustPage(t, b, "/portal/contact?lang=en"); !strings.Contains(page, `href="/portal/repositories?lang=en"`) {
		t.Error("the account page doesn't link to the repositories")
	}
	status, _, headers := comeBack(b, visitGitHub(t, b))
	if status != http.StatusSeeOther || headers.Get("Location") != chooseRepositoryPath+"?lang=en" {
		t.Fatalf("coming back answered %d to %q", status, headers.Get("Location"))
	}
	choose := mustPage(t, b, headers.Get("Location"))
	if !strings.Contains(choose, "ada/shop") || !strings.Contains(choose, `value="32"`) || strings.Contains(choose, "one-time-code") {
		t.Fatal("the confirmed repositories are missing, or the page holds GitHub's code")
	}
	status, _, headers = b.postRepositories(repositoriesPath, url.Values{"repository": {"31"}})
	if status != http.StatusSeeOther {
		t.Fatalf("the pick answered %d", status)
	}
	if page := mustPage(t, b, headers.Get("Location")); !strings.Contains(page, "ada/shop") || strings.Contains(page, "ada/blog") {
		t.Fatal("the page doesn't show exactly the connected repository")
	}
	var app, installation, owner int64
	if err := b.pool.QueryRow(t.Context(), `SELECT app_id,installation_id,owner_id FROM portal_repository_connections WHERE repository_id=31 AND client_id='client-ada'`).Scan(&app, &installation, &owner); err != nil || app != 5 || installation != 17 || owner != 42 {
		t.Fatalf("stored %d, %d, %d: %v", app, installation, owner, err)
	}
	// The list is gone, so the address leads back to the start.
	if status, _, _ := b.request(http.MethodGet, chooseRepositoryPath, nil, ""); status != http.StatusSeeOther {
		t.Errorf("a used list answered %d", status)
	}

	// GitHub is silent, and the customer can still stop.
	fake.names = nil
	if page := mustPage(t, b, repositoriesPath+"?lang=da"); !strings.Contains(page, "Repository nummer 31") {
		t.Error("a repository without a name isn't shown")
	}
	disconnectAfterTheQuestion(t, b)
}

func TestCustomerPreparesAnApplicationFileForAConnectedRepository(t *testing.T) {
	b, fake := repositoriesFixture(t)
	principal := authenticateExistingMember(t, b, "ada")
	if err := b.svc.connectRepository(t.Context(), principal, "client-ada", exampleRepository); err != nil {
		t.Fatal(err)
	}
	const path = repositoriesPath + "/application-file"
	for _, lang := range []string{"en", "da"} {
		page := mustPage(t, b, repositoriesPath+"?lang="+lang)
		if !strings.Contains(page, `action="`+path+`?lang=`+lang+`"`) || strings.Contains(page, `<option value="32"`) {
			t.Fatalf("%s settings form does not show the connected repositories", lang)
		}
		form := url.Values{
			"csrf_token": {b.csrf(repositoriesPath + "?lang=" + lang)}, "lang": {lang}, "repository": {"31"},
			"title": {""}, "product": {"website"}, "address": {"https://shop.example.test/"},
		}
		status, body, _ := b.request(http.MethodPost, path+"?lang="+lang, form, b.site.URL)
		if status != http.StatusOK || !strings.Contains(body, `id="application-file-text"`) || !strings.Contains(body, "title: shop") ||
			!strings.Contains(body, "https://shop.example.test/") || !strings.Contains(body, repository.SettingsPath) {
			t.Fatalf("%s did not get copyable YAML prefilled from its repository, status %d", lang, status)
		}
		form.Set("address", "http://shop.example.test/")
		status, body, _ = b.request(http.MethodPost, path+"?lang="+lang, form, b.site.URL)
		if status != http.StatusBadRequest || !strings.Contains(body, `role="alert"`) || strings.Contains(body, `id="application-file-text"`) {
			t.Fatalf("%s got a file for an invalid address, status %d", lang, status)
		}
		form.Set("repository", "32")
		form.Set("address", "https://shop.example.test/")
		status, body, _ = b.request(http.MethodPost, path+"?lang="+lang, form, b.site.URL)
		if status != http.StatusBadRequest || strings.Contains(body, `id="application-file-text"`) {
			t.Fatalf("%s got a file for an unconnected repository, status %d", lang, status)
		}
	}
	fake.names = nil
	if page := mustPage(t, b, repositoriesPath+"?lang=en"); strings.Contains(page, path) {
		t.Fatal("the page offers a settings file after it failed to confirm a repository name")
	}
	if got := fixtureCount(t, "portal_repository_connections"); got != 1 {
		t.Fatalf("preparing a file changed the connected repositories, count %d", got)
	}
}

func TestCustomerSuggestsApplicationFileFieldsFromTheSelectedRepository(t *testing.T) {
	b, fake := repositoriesFixture(t)
	ada := authenticateExistingMember(t, b, "ada")
	bo := joinWorkspace(t, b, "bo", "client-bo", "client")
	blog := customerRepository{AppID: 5, InstallationID: 18, OwnerID: 43, RepositoryID: 32}
	foreign := customerRepository{AppID: 5, InstallationID: 19, OwnerID: 44, RepositoryID: 33}
	for _, connection := range []customerRepository{exampleRepository, blog} {
		if err := b.svc.connectRepository(t.Context(), ada, "client-ada", connection); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.svc.connectRepository(t.Context(), bo, "client-bo", foreign); err != nil {
		t.Fatal(err)
	}
	fake.names[33] = "bo/foreign"
	var reads atomic.Int32
	fake.metadata = func(_ context.Context, connected repository.Connection) (repository.Metadata, error) {
		reads.Add(1)
		switch connected {
		case repository.Connection{Installation: 17, Owner: 42, ID: 31}:
			return repository.Metadata{Title: "shop", Homepage: "https://shop.example.test/"}, nil
		case repository.Connection{Installation: 18, Owner: 43, ID: 32}:
			return repository.Metadata{Title: "blog", Homepage: "https://blog.example.test/"}, nil
		default:
			t.Error("metadata read did not use the selected workspace connection")
			return repository.Metadata{}, repository.StepToken
		}
	}
	const path = repositoriesPath + "/application-file"
	form := url.Values{"intent": {"suggest"}, "repository": {"31"}, "product": {"website"}}
	checkFields := func(title, address string) {
		t.Helper()
		status, body, _ := b.postRepositories(path, form)
		if status != http.StatusOK || !strings.Contains(body, `value="`+title+`"`) ||
			!strings.Contains(body, `value="`+address+`"`) || strings.Contains(body, `id="application-file-text"`) {
			t.Fatalf("the suggestion did not return the expected editable fields, status %d", status)
		}
	}
	checkFields("shop", "https://shop.example.test/")
	form.Set("repository", "32")
	checkFields("blog", "https://blog.example.test/")
	form.Set("title", "Customer title")
	form.Set("address", "https://typed.example.test/")
	checkFields("Customer title", "https://typed.example.test/")
	form.Del("intent")
	status, body, _ := b.postRepositories(path, form)
	if status != http.StatusOK || !strings.Contains(body, "title: Customer title") ||
		!strings.Contains(body, `id="application-file-text"`) || !strings.Contains(body, "https://typed.example.test/") {
		t.Fatalf("the typed fields did not produce copyable YAML, status %d", status)
	}
	form.Set("repository", "33")
	form.Set("intent", "suggest")
	if status, _, _ = b.postRepositories(path, form); status != http.StatusBadRequest || reads.Load() != 3 {
		t.Fatalf("a repository in another workspace was offered, status %d, reads %d", status, reads.Load())
	}
}

// connectedRepositoryFixture is a repositoriesFixture where ada has connected the example repository.
func connectedRepositoryFixture(t *testing.T) (*browserFixture, *fakeRepositories) {
	t.Helper()
	b, fake := repositoriesFixture(t)
	ada := authenticateExistingMember(t, b, "ada")
	if err := b.svc.connectRepository(t.Context(), ada, "client-ada", exampleRepository); err != nil {
		t.Fatal(err)
	}
	return b, fake
}

func TestRepositoryFileSuggestionsCanBeUnavailable(t *testing.T) {
	b, fake := connectedRepositoryFixture(t)
	for _, trial := range []struct {
		name     string
		metadata repository.Metadata
		err      error
	}{
		{name: "missing"},
		{name: "invalid", metadata: repository.Metadata{Title: "Two\nlines", Homepage: "https://shop.example.test/?query=1"}},
		{name: "failed", metadata: repository.Metadata{Title: "Unavailable", Homepage: "https://shop.example.test/"}, err: repository.StepToken},
	} {
		t.Run(trial.name, func(t *testing.T) {
			fake.metadata = func(context.Context, repository.Connection) (repository.Metadata, error) {
				return trial.metadata, trial.err
			}
			status, body, _ := b.postRepositories(repositoriesPath+"/application-file", url.Values{"intent": {"suggest"}, "repository": {"31"}})
			if status != http.StatusOK ||
				!strings.Contains(body, `name="title" type="text" maxlength="120" value=""`) ||
				!strings.Contains(body, `name="address" type="url" maxlength="200" required value=""`) ||
				strings.Contains(body, `id="application-file-text"`) {
				t.Fatalf("the manual settings form was unavailable, status %d", status)
			}
		})
	}
}

// disconnectAfterTheQuestion follows the red link, and only the answer in the dialog disconnects.
func disconnectAfterTheQuestion(t *testing.T, b *browserFixture) {
	t.Helper()
	const link = `href="/portal/repositories?lang=en&amp;disconnect=31#confirm-disconnect"`
	if page := mustPage(t, b, repositoriesPath+"?lang=en"); !strings.Contains(page, link) || strings.Contains(page, "/repositories/disconnect") {
		t.Error("the page disconnects without asking")
	}
	if page := mustPage(t, b, repositoriesPath+"?lang=en&disconnect=32"); strings.Contains(page, "<dialog") {
		t.Error("the page asks about a repository that isn't connected")
	}
	if page := mustPage(t, b, repositoriesPath+"?lang=en&disconnect=31"); !strings.Contains(page, "<dialog open") || !strings.Contains(page, "/repositories/disconnect") {
		t.Error("the page doesn't ask first")
	}
	if status, _, _ := b.postRepositories(repositoriesPath+"/disconnect", url.Values{"repository": {"31"}}); status != http.StatusBadRequest || fixtureCount(t, "portal_repository_connections") != 1 {
		t.Errorf("disconnecting without an answer gave %d", status)
	}
	if status, _, _ := b.postRepositories(repositoriesPath+"/disconnect", url.Values{"repository": {"31"}, "confirm": {"yes"}}); status != http.StatusSeeOther || fixtureCount(t, "portal_repository_connections") != 0 {
		t.Errorf("disconnecting answered %d", status)
	}
}

func TestASilentGitHubDoesNotHoldThePage(t *testing.T) {
	b, fake := repositoriesFixture(t)
	for i, installation := range []int64{17, 18} {
		one := exampleRepository
		one.InstallationID, one.RepositoryID = installation, int64(31+i)
		if err := b.svc.connectRepository(t.Context(), authenticateExistingMember(t, b, "ada"), "client-ada", one); err != nil {
			t.Fatal(err)
		}
	}
	silent := make(chan struct{})
	var asked atomic.Int32
	fake.naming = func() { asked.Add(1); <-silent }
	started := time.Now()
	page := mustPage(t, b, repositoriesPath+"?lang=en")
	if took := time.Since(started); took > 2*repositoryNamesTime {
		t.Errorf("the page took %s", took)
	}
	if !strings.Contains(page, "Repository number 31") || !strings.Contains(page, "Repository number 32") {
		t.Error("the page doesn't show both by number")
	}
	close(silent)
	time.Sleep(50 * time.Millisecond)
	if asked.Load() != 1 {
		t.Errorf("GitHub was asked %d times, also after the page had stopped waiting", asked.Load())
	}
}

func TestASilentGitHubDoesNotHoldThePersonWhoComesBack(t *testing.T) {
	b, fake := repositoriesFixture(t)
	silent := make(chan struct{})
	defer close(silent)
	// The held calls end with the test, and never both write to the fixture.
	fake.confirming = func() {
		<-silent
		runtime.Goexit()
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	person, visit := Principal{subject: "ada"}, repositoryVisit{Account: 812}
	for _, visit.Install = range []bool{false, true} {
		problems := make(chan repositoryProblem, 1)
		go func(visit repositoryVisit) {
			_, problem := (&browser{foundation: b.svc}).confirmRepositories(ctx, person, visit, url.Values{"code": {"one-time-code"}, "installation_id": {"17"}})
			problems <- problem
		}(visit)
		select {
		case problem := <-problems:
			if problem != repositoryNoAnswer {
				t.Errorf("the page says %q (install page: %v)", problem, visit.Install)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("the person still waits for GitHub (install page: %v)", visit.Install)
		}
	}
}

func TestTheChosenLanguageComesBackFromGitHub(t *testing.T) {
	b, fake := repositoriesFixture(t)
	leave := func() url.Values {
		form := url.Values{"lang": {"da"}, "csrf_token": {b.csrf(repositoriesPath + "?lang=da")}}
		_, body, _ := b.request(http.MethodPost, repositoriesPath+"/connect?lang=da", form, b.site.URL)
		address, err := url.Parse(brokerHandoffAddress(t, body))
		if err != nil {
			t.Fatal(err)
		}
		return url.Values{"state": {address.Query().Get("state")}, "code": {"one-time-code"}, "installation_id": {"17"}}
	}
	if _, _, headers := comeBack(b, leave()); headers.Get("Location") != chooseRepositoryPath+"?lang=da" {
		t.Errorf("a Danish customer comes back to %q", headers.Get("Location"))
	}
	fake.choices = nil
	if _, page, _ := comeBack(b, leave()); !strings.Contains(page, `<html lang="da">`) {
		t.Error("a Danish customer gets the message in English")
	}
}

// signOutDuringFlag signs the person out while a setting is read, the one that is left after some others.
type signOutDuringFlag struct {
	openfeature.FeatureProvider
	left    int
	signOut func()
}

func (p *signOutDuringFlag) BooleanEvaluation(ctx context.Context, key string, fallback bool, evaluation openfeature.FlattenedContext) openfeature.BoolResolutionDetail {
	if p.left--; p.left == 0 {
		p.signOut()
	}
	return p.FeatureProvider.BooleanEvaluation(ctx, key, fallback, evaluation)
}

// A request reads settings at many points. Another tab signs out at each of them in turn, until the
// request is done before it comes to that.
func TestAnotherTabCanSignOutAtAnyMoment(t *testing.T) {
	flags := map[string]memprovider.InMemoryFlag{}
	for _, name := range repositoryFlags {
		flags[name] = memprovider.InMemoryFlag{Key: name, State: memprovider.Enabled, DefaultVariant: "on", Variants: map[string]any{"on": true}}
	}
	for name, request := range map[string]func(*browserFixture, string, url.Values) int{
		"leaving": func(b *browserFixture, token string, _ url.Values) int {
			status, _, _ := b.request(http.MethodPost, repositoriesPath+"/connect", url.Values{"lang": {"en"}, "csrf_token": {token}}, b.site.URL)
			return status
		},
		"coming back": func(b *browserFixture, _ string, answer url.Values) int {
			status, _, _ := comeBack(b, answer)
			return status
		},
	} {
		t.Run(name, func(t *testing.T) {
			b, _ := repositoriesFixture(t)
			for moment := 1; ; moment++ {
				token, answer := b.csrf(repositoriesPath+"?lang=en"), visitGitHub(t, b)
				provider := &signOutDuringFlag{memprovider.NewInMemoryProvider(flags), moment, func() { fixtureExec(t, migrationDB(t), `DELETE FROM portal_sessions`) }}
				if err := b.flags.SetProviderAndWait(t.Context(), provider); err != nil {
					t.Fatal(err)
				}
				status := request(b, token, answer)
				if provider.left > 0 {
					if moment < 5 || status == http.StatusForbidden {
						t.Fatalf("the request answered %d after only %d settings", status, moment-1)
					}
					return
				}
				if status != http.StatusForbidden || fixtureCount(t, "portal_sessions") != 0 {
					t.Errorf("signing out at setting %d: answered %d and left %d sessions", moment, status, fixtureCount(t, "portal_sessions"))
				}
				setFixturePortalFlags(t, b, repositoryFlags, []any{true, true})
				b.finish(b.start())
			}
		})
	}
}

func TestTwoAnswersAtOnceUseOneVisitOnce(t *testing.T) {
	b, fake := repositoriesFixture(t)
	answer := visitGitHub(t, b)
	inside, second := false, 0
	fake.during = func() {
		if !inside {
			inside = true
			second, _, _ = comeBack(b, answer)
		}
	}
	if first, _, _ := comeBack(b, answer); first != http.StatusSeeOther || second != http.StatusBadRequest || len(fake.asked) != 1 {
		t.Errorf("answered %d and %d, and asked GitHub %d times", first, second, len(fake.asked))
	}
}

func TestOnlyTheVisitThatLeftCanComeBack(t *testing.T) {
	refused := func(t *testing.T, b *browserFixture, fake *fakeRepositories, answer url.Values, want int) {
		t.Helper()
		asked := len(fake.asked)
		if status, _, _ := comeBack(b, answer); status != want || len(fake.asked) != asked {
			t.Fatalf("answered %d, want %d, and asked GitHub %d times", status, want, len(fake.asked)-asked)
		}
		if status, _, _ := b.request(http.MethodGet, chooseRepositoryPath, nil, ""); want != http.StatusForbidden && status != http.StatusSeeOther {
			t.Fatal("there is a list to choose from")
		}
	}
	t.Run("changed", func(t *testing.T) {
		b, fake := repositoriesFixture(t)
		answer := visitGitHub(t, b)
		right := answer.Get("state")
		answer.Set("state", right+"x")
		refused(t, b, fake, answer, http.StatusBadRequest)
		// The value was used up by the wrong answer.
		answer.Set("state", right)
		refused(t, b, fake, answer, http.StatusBadRequest)
	})
	t.Run("never left", func(t *testing.T) {
		b, fake := repositoriesFixture(t)
		refused(t, b, fake, url.Values{"state": {""}, "code": {"one-time-code"}, "installation_id": {"17"}}, http.StatusBadRequest)
	})
	t.Run("repeated", func(t *testing.T) {
		b, fake := repositoriesFixture(t)
		answer := visitGitHub(t, b)
		fake.choices = nil
		if status, _, _ := comeBack(b, answer); status != http.StatusConflict || len(fake.asked) != 1 {
			t.Fatalf("a visit without repositories answered %d", status)
		}
		refused(t, b, fake, answer, http.StatusBadRequest)
	})
	t.Run("another sign-in", func(t *testing.T) {
		b, fake := repositoriesFixture(t)
		answer := visitGitHub(t, b)
		b.request(http.MethodPost, "/portal/logout?lang=en", url.Values{"csrf_token": {b.csrf(repositoriesPath)}}, b.site.URL)
		refused(t, b, fake, answer, http.StatusForbidden)
		b.finish(b.start())
		refused(t, b, fake, answer, http.StatusBadRequest)
	})
	t.Run("no longer an owner", func(t *testing.T) {
		b, fake := repositoriesFixture(t)
		answer := visitGitHub(t, b)
		fixtureExec(t, migrationDB(t), `UPDATE portal_memberships SET revoked=true WHERE subject='ada'`)
		refused(t, b, fake, answer, http.StatusForbidden)
	})
	t.Run("another linked account", func(t *testing.T) {
		b, fake := repositoriesFixture(t)
		answer := visitGitHub(t, b)
		fake.account = 813
		refused(t, b, fake, answer, http.StatusConflict)
	})
	t.Run("waits for approval", func(t *testing.T) {
		b, fake := repositoriesFixture(t)
		answer := visitGitHub(t, b)
		answer.Set("setup_action", "request")
		refused(t, b, fake, answer, http.StatusConflict)
	})
}

func TestSomebodyWithTheAppNeedsNoInstallation(t *testing.T) {
	b, fake := repositoriesFixture(t)
	answer := signInAtGitHub(t, b)
	// A number in this address means nothing, because GitHub didn't put it there.
	answer.Set("installation_id", "99")
	status, _, headers := comeBack(b, answer)
	if status != http.StatusSeeOther || !slices.Equal(fake.asked, []string{"all one-time-code"}) {
		t.Fatalf("coming back answered %d and asked %q", status, fake.asked)
	}
	page := mustPage(t, b, headers.Get("Location"))
	if !strings.Contains(page, "ada/shop") || !strings.Contains(page, `action="/portal/repositories/install?lang=en"`) {
		t.Fatal("the list or the way to more repositories is missing")
	}
	if status, _, _ := b.postRepositories(repositoriesPath, url.Values{"repository": {"33"}}); status != http.StatusBadRequest {
		t.Errorf("a repository that GitHub didn't list answered %d", status)
	}
	if status, _, _ := b.postRepositories(repositoriesPath, url.Values{"repository": {"32"}}); status != http.StatusSeeOther {
		t.Errorf("the pick answered %d", status)
	}
}

func TestSomebodyWithoutTheAppGoesOnToInstallIt(t *testing.T) {
	b, fake := repositoriesFixture(t)
	fake.notInstalled = true
	first := signInAtGitHub(t, b)
	status, body, _ := comeBack(b, first)
	if status != http.StatusOK {
		t.Fatalf("coming back without the App answered %d", status)
	}
	installed := url.Values{"state": {leftFor(t, body, "/apps/made-up/installations/new")}, "code": {"another-code"}, "installation_id": {"17"}, "setup_action": {"install"}}
	if installed.Get("state") == first.Get("state") {
		t.Fatal("the second trip has the used value")
	}
	if status, _, _ := comeBack(b, installed); status != http.StatusSeeOther || !slices.Equal(fake.asked, []string{"all one-time-code", "another-code"}) {
		t.Errorf("after installing: answered %d, asked %q", status, fake.asked)
	}
}

func TestAnInstallationMustBeNamed(t *testing.T) {
	b, fake := repositoriesFixture(t)
	answer := visitGitHub(t, b)
	answer.Del("installation_id")
	if status, _, _ := comeBack(b, answer); status != http.StatusConflict || len(fake.asked) != 0 {
		t.Errorf("answered %d and asked %q", status, fake.asked)
	}
}

func TestAVisitBelongsToOneMembershipForTenMinutes(t *testing.T) {
	ada, now := Principal{membershipIncarnation: "7"}, time.Now()
	visit := repositoryVisit{repositoryScope: newRepositoryScope(ada), Value: "value"}
	for name, test := range map[string]struct {
		value string
		who   Principal
		at    time.Time
		want  bool
	}{
		"right":             {"value", ada, now.Add(9 * time.Minute), true},
		"another value":     {"other", ada, now, false},
		"too late":          {"value", ada, now.Add(11 * time.Minute), false},
		"another workspace": {"value", Principal{membershipIncarnation: "8"}, now, false},
		"nobody":            {"value", Principal{}, now, false},
	} {
		if got := visit.answers(test.value, test.who, test.at); got != test.want {
			t.Errorf("%s: got %t", name, got)
		}
	}
	if (repositoryVisit{repositoryScope: visit.repositoryScope}).answers("", ada, now) {
		t.Error("a visit without a value was accepted")
	}
}

func TestOnlyAConfirmedRepositoryIsConnected(t *testing.T) {
	b, fake := repositoriesFixture(t)
	// Without a list there is nothing to pick from.
	if status, _, _ := b.postRepositories(repositoriesPath, url.Values{"repository": {"31"}}); status != http.StatusConflict {
		t.Errorf("a pick without a list answered %d", status)
	}
	if status, _, _ := comeBack(b, visitGitHub(t, b)); status != http.StatusSeeOther {
		t.Fatalf("coming back answered %d", status)
	}
	for _, picked := range []url.Values{{"repository": {"33"}}, {"repository": {""}}, {}, {"repository": {"31", "32"}}, {"repository": {"31"}, "installation": {"9"}}} {
		if status, _, _ := b.postRepositories(repositoriesPath, picked); status != http.StatusBadRequest {
			t.Errorf("%v answered %d", picked, status)
		}
	}
	if fixtureCount(t, "portal_repository_connections") != 0 {
		t.Error("a repository was connected that GitHub didn't confirm")
	}
	// Another customer was first.
	bo := joinWorkspace(t, b, "bo", "client-bo", "client")
	if err := b.svc.connectRepository(t.Context(), bo, "client-bo", exampleRepository); err != nil {
		t.Fatal(err)
	}
	status, page, _ := b.postRepositories(repositoriesPath, url.Values{"repository": {"31"}})
	if status != http.StatusConflict || !strings.Contains(page, "another workspace") || strings.Contains(page, "client-bo") {
		t.Errorf("a repository of another customer answered %d", status)
	}
	if !slices.Equal(fake.asked, []string{"one-time-code"}) {
		t.Errorf("GitHub was asked with %q", fake.asked)
	}
}

func TestSigningOutWhileWeWaitStays(t *testing.T) {
	b, fake := repositoriesFixture(t)
	signOut := func() { fixtureExec(t, migrationDB(t), `DELETE FROM portal_sessions`) }
	answer := visitGitHub(t, b)
	fake.during = signOut
	if status, _, _ := comeBack(b, answer); status != http.StatusForbidden || fixtureCount(t, "portal_sessions") != 0 {
		t.Errorf("coming back after signing out answered %d and left a session", status)
	}
	fake.during = nil
	b.finish(b.start())
	if err := b.svc.connectRepository(t.Context(), authenticateExistingMember(t, b, "ada"), "client-ada", exampleRepository); err != nil {
		t.Fatal(err)
	}
	answer = visitGitHub(t, b)
	fake.choices, fake.naming = nil, signOut
	if status, _, _ := comeBack(b, answer); status != http.StatusForbidden || fixtureCount(t, "portal_sessions") != 0 {
		t.Errorf("signing out while GitHub told the names answered %d and left a session", status)
	}
	fake.naming = nil
	b.finish(b.start())
	fake.during = signOut
	if status, _, _ := b.postRepositories(repositoriesPath+"/connect", url.Values{}); status != http.StatusForbidden || fixtureCount(t, "portal_sessions") != 0 {
		t.Errorf("the button answered %d after signing out and left a session", status)
	}
}

func TestRepositoryRefusalsSayWhatToDo(t *testing.T) {
	alert := regexp.MustCompile(`(?s)<p role="alert" class="form-error">\s*(.+?)\s*</p>`)
	for name, test := range map[string]struct {
		change func(*fakeRepositories)
		status int
		says   string
	}{
		"no linked account":  {func(f *fakeRepositories) { f.account = 0 }, http.StatusConflict, "First link GitHub"},
		"no answer about it": {func(f *fakeRepositories) { f.accountErr = errors.New("private detail") }, http.StatusServiceUnavailable, "Try again in a few minutes"},
		"not confirmed":      {func(f *fakeRepositories) { f.choicesErr = repository.StepPerson }, http.StatusConflict, "GitHub did not confirm"},
		"nothing to choose":  {func(f *fakeRepositories) { f.choices = nil }, http.StatusConflict, "not an administrator"},
	} {
		t.Run(name, func(t *testing.T) {
			b, fake := repositoriesFixture(t)
			test.change(fake)
			status, page, _ := b.postRepositories(repositoriesPath+"/connect", url.Values{})
			if status == http.StatusOK {
				answer := visitGitHub(t, b)
				status, page, _ = comeBack(b, answer)
			}
			found := alert.FindStringSubmatch(page)
			if status != test.status || len(found) != 2 || !strings.Contains(found[1], test.says) || strings.Contains(page, "private detail") ||
				!strings.Contains(page, `href="/portal/repositories?lang=da"`) {
				t.Errorf("answered %d with %q", status, found)
			}
		})
	}
}

func TestRepositoriesAreOffByDefault(t *testing.T) {
	b, fake := repositoriesFixture(t)
	answer := visitGitHub(t, b)
	token := b.csrf(repositoriesPath)
	gone := func(when string) {
		t.Helper()
		for _, request := range [][2]string{
			{http.MethodGet, repositoriesPath}, {http.MethodGet, chooseRepositoryPath}, {http.MethodGet, repositoriesPath + "/return?" + answer.Encode()},
			{http.MethodPost, repositoriesPath}, {http.MethodPost, repositoriesPath + "/connect"}, {http.MethodPost, repositoriesPath + "/install"}, {http.MethodPost, repositoriesPath + "/disconnect"},
			{http.MethodPost, repositoriesPath + "/application-file"},
		} {
			if status, _, _ := b.request(request[0], request[1], url.Values{"csrf_token": {token}, "lang": {"en"}}, b.site.URL); status != http.StatusNotFound {
				t.Errorf("%s: %s %s answered %d", when, request[0], request[1], status)
			}
		}
		if strings.Contains(mustPage(t, b, "/portal/contact?lang=en"), repositoriesPath) {
			t.Errorf("%s: the account page links to it", when)
		}
	}
	setFixturePortalFlags(t, b, repositoryFlags, []any{true, nil})
	gone("no setting")
	setFixturePortalFlags(t, b, repositoryFlags, []any{true, true})
	b.svc.repositories = nil
	gone("no App")
	if len(fake.asked) != 0 {
		t.Error("GitHub was asked while the page is off")
	}
}

// Everything the page stores goes through this one function. A session that another tab has signed
// out or used meanwhile must stay as it is.
func TestOnlyTheSessionThatTheRequestSawIsChanged(t *testing.T) {
	b, _ := repositoriesFixture(t)
	page := &browser{foundation: b.svc, sessions: &scs.SessionManager{Codec: scs.GobCodec{}}}
	var first repositoryClient
	if err := b.pool.QueryRow(t.Context(), `SELECT token,data FROM portal_sessions`).Scan(&first.snapshot.key, &first.snapshot.data); err != nil {
		t.Fatal(err)
	}
	second := first
	visit := repositoryVisit{Value: "value", Lang: "da"}
	if err := page.keepForRepository(t.Context(), &first, repositoryVisitKey, visit); err != nil {
		t.Fatal(err)
	}
	var found repositoryVisit
	if !first.kept(page, repositoryVisitKey, &found) || found != visit || second.kept(page, repositoryVisitKey, &found) {
		t.Error("the visit isn't kept, or an older look at the session shows it")
	}
	if err := page.keepForRepository(t.Context(), &second, repositoryChoicesKey, repositoryChoices{}); !errors.Is(err, ErrDenied) {
		t.Errorf("a session that was used meanwhile gave %v", err)
	}
	fixtureExec(t, migrationDB(t), `DELETE FROM portal_sessions`)
	if err := page.keepForRepository(t.Context(), &first, repositoryVisitKey, nil); !errors.Is(err, ErrDenied) || fixtureCount(t, "portal_sessions") != 0 {
		t.Errorf("a session that was signed out gave %v", err)
	}
}

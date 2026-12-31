package identity

// cspell:words fortsæt

import (
	"bytes"
	"cmp"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/alexedwards/scs/v2"
	"github.com/justinas/nosurf"
	"github.com/open-feature/go-sdk/openfeature"

	"github.com/devantler-tech/business-site/server/internal/repository"
)

const (
	repositoriesPath     = "/portal/repositories"
	chooseRepositoryPath = repositoriesPath + "/choose"

	// repositoryVisitTime is how long one trip to GitHub, and the pick afterwards, may take.
	repositoryVisitTime = 10 * time.Minute
	// repositoryAnswerTime leaves room to answer before the server ends the connection.
	repositoryAnswerTime = 20 * time.Second
	repositoryNamesTime  = 5 * time.Second

	repositoryVisitKey   = "repository_visit"
	repositoryChoicesKey = "repository_choices"
)

// CustomerRepositories is our public GitHub App, and the GitHub accounts that customers have
// linked to their sign-in.
type CustomerRepositories interface {
	// AppID is the App's number on GitHub.
	AppID() int64
	// InstallPage is the address of GitHub's install page. GitHub sends value back with the person.
	InstallPage(value string) string
	// SignInPage is the address where GitHub confirms the person when our App is already
	// installed. GitHub sends value back with them there too.
	SignInPage(value string) string
	// Account is the number of the GitHub account that is linked to this sign-in, or 0 without one.
	Account(ctx context.Context, subject string) (int64, error)
	// Choices are the repositories that GitHub confirms for this person, as repository.App describes.
	Choices(ctx context.Context, code string, person, installation int64) ([]repository.Choice, error)
	// AllChoices are the same for every installation of our App that GitHub lists for this person.
	AllChoices(ctx context.Context, code string, person int64) ([]repository.Choice, error)
	// Names are what GitHub calls these repositories of one installation now.
	Names(ctx context.Context, installation, owner int64, repositories []int64) (map[int64]string, error)
	// Message is what GitHub sent about an installation, once its signature is checked.
	Message(body io.Reader, headers http.Header) (repository.InstallationWebhook, error)
}

// LinkCustomerRepositories supplies the App before serving. Without it there is no page.
func (s *Foundation) LinkCustomerRepositories(repositories CustomerRepositories) error {
	if s == nil || repositories == nil {
		return ErrDenied
	}
	s.repositories = repositories
	return nil
}

func (s *Foundation) repositoriesReady(ctx context.Context) bool {
	if s.repositories == nil || !s.ready(ctx) {
		return false
	}
	on, err := s.flags.BooleanValue(ctx, "portal-repositories", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && on && ctx.Err() == nil
}

// repositoryScope is who a trip to GitHub belongs to. It is kept in the person's own session.
type repositoryScope struct {
	Membership string
	Until      time.Time
}

func newRepositoryScope(p Principal) repositoryScope {
	return repositoryScope{Membership: p.membershipIncarnation, Until: time.Now().Add(repositoryVisitTime)}
}

func (s repositoryScope) current(p Principal, now time.Time) bool {
	return s.Membership != "" && s.Membership == p.membershipIncarnation && now.Before(s.Until)
}

// repositoryVisit is one trip to GitHub.
type repositoryVisit struct {
	repositoryScope
	Value   string
	Account int64
	// Install is set for a trip to the install page. The answer then names one installation.
	Install bool
	// Lang is the customer's choice, because GitHub sends nobody back with it.
	Lang string
}

// answers reports whether the person who came back is the one who left, for the same workspace.
func (v repositoryVisit) answers(value string, p Principal, now time.Time) bool {
	return v.Value != "" && subtle.ConstantTimeCompare([]byte(v.Value), []byte(value)) == 1 && v.current(p, now)
}

// repositoryChoices is the list that GitHub confirmed. Nothing outside it can be connected.
type repositoryChoices struct {
	repositoryScope
	Repositories []repository.Choice
}

type repositoryProblem string

const (
	repositoryVisitEnded    repositoryProblem = "ended"
	repositoryNoAccount     repositoryProblem = "account"
	repositoryNeedsApproval repositoryProblem = "approval"
	repositoryUnconfirmed   repositoryProblem = "unconfirmed"
	repositoryNoneToChoose  repositoryProblem = "none"
	repositoryNotChosen     repositoryProblem = "not-chosen"
	repositoryElsewhere     repositoryProblem = "elsewhere"
	repositoryNoAnswer      repositoryProblem = "no-answer"
	// repositoryNotInstalled is never shown: the person goes on to the install page.
	repositoryNotInstalled repositoryProblem = "not-installed"
)

type connectedRepository struct {
	ID   int64
	Name string // empty when GitHub doesn't tell it now
}

type repositoriesPage struct {
	pageData
	Settings  string
	Problem   repositoryProblem
	Connected []connectedRepository
	// Choosing shows the confirmed list instead of what is connected.
	Choosing bool
	Choices  []repository.Choice
	// Disconnecting is the connected repository that the page asks about.
	Disconnecting int64
}

// repositoryClient is a signed-in owner of a workspace, as they were when the request started.
type repositoryClient struct {
	principal Principal
	workspace string
	snapshot  durableResponseSnapshot
}

func (b *browser) repositoryClient(w http.ResponseWriter, r *http.Request) (repositoryClient, bool) {
	ctx, cancel, snapshot, current := b.captureWorkResponse(r)
	defer cancel()
	if current && !b.agentView {
		workspace, role, err := b.foundation.membership(ctx, snapshot.original.principal)
		if err == nil && role == "client" {
			return repositoryClient{principal: snapshot.original.principal, workspace: workspace, snapshot: snapshot}, true
		}
	}
	b.render(w, r, http.StatusForbidden, "error", "", "")
	return repositoryClient{}, false
}

func (b *browser) showRepositories(w http.ResponseWriter, r *http.Request) {
	if client, ok := b.repositoryClient(w, r); ok {
		b.renderRepositories(w, r, client, http.StatusOK, "")
	}
}

// beginRepositoryVisit asks GitHub who the person is. That works also when our App is already
// installed, where the install page sends nobody back.
func (b *browser) beginRepositoryVisit(w http.ResponseWriter, r *http.Request) {
	b.leaveForGitHub(w, r, false)
}

// beginRepositoryInstallation is for giving our App access to more.
func (b *browser) beginRepositoryInstallation(w http.ResponseWriter, r *http.Request) {
	b.leaveForGitHub(w, r, true)
}

func (b *browser) leaveForGitHub(w http.ResponseWriter, r *http.Request, install bool) {
	client, ok := b.repositoryClient(w, r)
	if !ok {
		return
	}
	if !singleFormFields(r, "csrf_token", "lang") {
		b.render(w, r, http.StatusBadRequest, "error", "", "")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), repositoryAnswerTime)
	defer cancel()
	account, err := b.foundation.repositories.Account(ctx, client.principal.subject)
	if !b.stillSignedIn(w, r, client) {
		return
	}
	if err != nil {
		b.renderRepositories(w, r, client, http.StatusServiceUnavailable, repositoryNoAnswer)
		return
	}
	if account == 0 {
		b.renderRepositories(w, r, client, http.StatusConflict, repositoryNoAccount)
		return
	}
	b.openGitHub(w, r, client, account, install)
}

// openGitHub starts a trip with a new one-time value.
func (b *browser) openGitHub(w http.ResponseWriter, r *http.Request, client repositoryClient, account int64, install bool) {
	d := b.data(r, "github-handoff", "", "")
	// The page's own settings were just read, and that can take a while too.
	if !b.stillSignedIn(w, r, client) {
		return
	}
	visit := repositoryVisit{repositoryScope: newRepositoryScope(client.principal), Value: secret(), Account: account, Install: install, Lang: d.Lang}
	if !b.keepForRepository(r.Context(), repositoryVisitKey, visit) {
		b.render(w, r, http.StatusServiceUnavailable, "unavailable", "", "")
		return
	}
	d.Title = d.Words("Connect a GitHub repository", "Forbind et GitHub-repository")
	d.Action, d.BrokerURL = d.Words("Continue", "Fortsæt"), b.foundation.repositories.SignInPage(visit.Value)
	if install {
		d.BrokerURL = b.foundation.repositories.InstallPage(visit.Value)
	}
	b.renderPortalPage(w, http.StatusOK, d)
}

// endRepositoryVisit is where GitHub sends the person afterwards. Anybody can open this address
// with anything in it, so it changes nothing but the one-time value until that has matched.
func (b *browser) endRepositoryVisit(w http.ResponseWriter, r *http.Request) {
	var visit repositoryVisit
	found := b.takeForRepository(r.Context(), repositoryVisitKey, &visit)
	if visit.Lang != "" {
		r = withLanguage(r, visit.Lang)
	}
	// Used up for good before anything else, also when the rest of this request fails.
	if found {
		if _, _, err := b.sessions.Commit(r.Context()); err != nil {
			b.render(w, r, http.StatusServiceUnavailable, "unavailable", "", "")
			return
		}
	}
	client, ok := b.repositoryClient(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	if !found || !visit.answers(query.Get("state"), client.principal, time.Now()) {
		b.renderRepositories(w, r, client, http.StatusBadRequest, repositoryVisitEnded)
		return
	}
	choices, problem := b.confirmRepositories(r.Context(), client.principal, visit, query)
	if !b.stillSignedIn(w, r, client) {
		return
	}
	if problem == repositoryNotInstalled {
		b.openGitHub(w, r, client, visit.Account, true)
		return
	}
	if problem != "" {
		status := http.StatusConflict
		if problem == repositoryNoAnswer {
			status = http.StatusServiceUnavailable
		}
		b.renderRepositories(w, r, client, status, problem)
		return
	}
	if !b.keepForRepository(r.Context(), repositoryChoicesKey, repositoryChoices{newRepositoryScope(client.principal), choices}) {
		b.render(w, r, http.StatusServiceUnavailable, "unavailable", "", "")
		return
	}
	// The next address holds nothing that GitHub sent.
	http.Redirect(w, r, chooseRepositoryPath+"?lang="+language(r), http.StatusSeeOther)
}

// confirmRepositories asks GitHub what the person who came back may connect.
func (b *browser) confirmRepositories(ctx context.Context, p Principal, visit repositoryVisit, query url.Values) ([]repository.Choice, repositoryProblem) {
	if query.Get("setup_action") == "request" {
		return nil, repositoryNeedsApproval
	}
	var installation int64
	if visit.Install {
		var err error
		if installation, err = strconv.ParseInt(query.Get("installation_id"), 10, 64); err != nil {
			return nil, repositoryUnconfirmed
		}
	}
	ctx, cancel := context.WithTimeout(ctx, repositoryAnswerTime)
	defer cancel()
	account, err := b.foundation.repositories.Account(ctx, p.subject)
	if err != nil {
		return nil, repositoryNoAnswer
	}
	if account != visit.Account {
		return nil, repositoryUnconfirmed
	}
	var choices []repository.Choice
	if visit.Install {
		choices, err = b.foundation.repositories.Choices(ctx, query.Get("code"), account, installation)
	} else {
		choices, err = b.foundation.repositories.AllChoices(ctx, query.Get("code"), account)
	}
	if errors.Is(err, repository.StepNotInstalled) {
		return nil, repositoryNotInstalled
	}
	if err != nil {
		return nil, repositoryUnconfirmed
	}
	if len(choices) == 0 {
		return nil, repositoryNoneToChoose
	}
	return choices, ""
}

// stillSignedIn runs after every wait for another service. The person may have signed out in the
// meantime, and saving this request's session would then sign them in again.
func (b *browser) stillSignedIn(w http.ResponseWriter, r *http.Request, client repositoryClient) bool {
	if b.durableSnapshotAllowed(r.Context(), client.snapshot, client.workspace, "client", b.foundation.pool) {
		return true
	}
	// A request that only reads saves nothing, so another tab's session stays as it is.
	if b.sessions.Status(r.Context()) != scs.Unmodified {
		if err := b.sessions.Destroy(r.Context()); err != nil {
			b.render(w, r, http.StatusServiceUnavailable, "unavailable", "", "")
			return false
		}
	}
	b.render(w, r, http.StatusForbidden, "error", "", "")
	return false
}

func (b *browser) chooseRepository(w http.ResponseWriter, r *http.Request) {
	client, ok := b.repositoryClient(w, r)
	if !ok {
		return
	}
	choices, ok := b.confirmedRepositories(r.Context(), client.principal)
	if !ok {
		http.Redirect(w, r, repositoriesPath+"?lang="+language(r), http.StatusSeeOther)
		return
	}
	b.renderRepositoryChoices(w, r, client, http.StatusOK, choices, "")
}

// pickRepository connects one repository from the confirmed list.
func (b *browser) pickRepository(w http.ResponseWriter, r *http.Request) {
	client, ok := b.repositoryClient(w, r)
	if !ok {
		return
	}
	if !singleFormFields(r, "csrf_token", "lang", "repository") {
		b.render(w, r, http.StatusBadRequest, "error", "", "")
		return
	}
	choices, ok := b.confirmedRepositories(r.Context(), client.principal)
	if !ok {
		b.renderRepositories(w, r, client, http.StatusConflict, repositoryVisitEnded)
		return
	}
	at := slices.IndexFunc(choices, func(c repository.Choice) bool {
		return strconv.FormatInt(c.ID, 10) == r.PostForm.Get("repository")
	})
	if at < 0 {
		b.renderRepositoryChoices(w, r, client, http.StatusBadRequest, choices, repositoryNotChosen)
		return
	}
	picked := choices[at]
	err := b.foundation.connectRepository(r.Context(), client.principal, client.workspace, customerRepository{
		AppID: b.foundation.repositories.AppID(), InstallationID: picked.Installation, OwnerID: picked.Owner, RepositoryID: picked.ID,
	})
	if errors.Is(err, errRepositoryTaken) {
		b.renderRepositoryChoices(w, r, client, http.StatusConflict, choices, repositoryElsewhere)
		return
	}
	if err == nil {
		b.sessions.Remove(r.Context(), repositoryChoicesKey)
	}
	b.endRepositoryChange(w, r, err)
}

func (b *browser) disconnectChosenRepository(w http.ResponseWriter, r *http.Request) {
	client, ok := b.repositoryClient(w, r)
	if !ok {
		return
	}
	valid := singleFormFields(r, "csrf_token", "lang", "repository", "confirm")
	id, err := strconv.ParseInt(r.PostForm.Get("repository"), 10, 64)
	if !valid || err != nil || r.PostForm.Get("confirm") != "yes" {
		b.render(w, r, http.StatusBadRequest, "error", "", "")
		return
	}
	b.endRepositoryChange(w, r, b.foundation.disconnectRepository(r.Context(), client.principal, client.workspace, id))
}

func (b *browser) endRepositoryChange(w http.ResponseWriter, r *http.Request, err error) {
	if err == nil {
		http.Redirect(w, r, repositoriesPath+"?lang="+language(r), http.StatusSeeOther)
		return
	}
	status, page := http.StatusServiceUnavailable, "unavailable"
	if errors.Is(err, ErrDenied) {
		status, page = http.StatusForbidden, "error"
	}
	b.render(w, r, status, page, "", "")
}

// keepForRepository stores something for this trip in the person's session, never in the page.
func (b *browser) keepForRepository(ctx context.Context, key string, value any) bool {
	kept, err := json.Marshal(value)
	if err == nil {
		b.sessions.Put(ctx, key, kept)
	}
	return err == nil
}

func (b *browser) takeForRepository(ctx context.Context, key string, value any) bool {
	return json.Unmarshal(b.sessions.PopBytes(ctx, key), value) == nil
}

func (b *browser) confirmedRepositories(ctx context.Context, p Principal) ([]repository.Choice, bool) {
	var confirmed repositoryChoices
	if json.Unmarshal(b.sessions.GetBytes(ctx, repositoryChoicesKey), &confirmed) != nil || !confirmed.current(p, time.Now()) {
		return nil, false
	}
	return confirmed.Repositories, true
}

func (b *browser) renderRepositories(w http.ResponseWriter, r *http.Request, client repositoryClient, status int, problem repositoryProblem) {
	stored, err := b.foundation.connectedRepositories(r.Context(), client.principal, client.workspace)
	if err != nil {
		b.render(w, r, http.StatusServiceUnavailable, "unavailable", "", "")
		return
	}
	page := b.repositoriesFrame(r, nosurf.Token(r))
	page.Problem = problem
	page.Connected = b.namedRepositories(r.Context(), stored)
	// Anything that isn't a number asks about nothing.
	page.Disconnecting, _ = strconv.ParseInt(r.URL.Query().Get("disconnect"), 10, 64)
	b.writeRepositories(w, r, client, status, page)
}

func (b *browser) renderRepositoryChoices(w http.ResponseWriter, r *http.Request, client repositoryClient, status int, choices []repository.Choice, problem repositoryProblem) {
	page := b.repositoriesFrame(r, nosurf.Token(r))
	page.Choosing, page.Choices, page.Problem = true, choices, problem
	b.writeRepositories(w, r, client, status, page)
}

func (b *browser) writeRepositories(w http.ResponseWriter, r *http.Request, client repositoryClient, status int, page repositoriesPage) {
	page.ClientTasks = b.clientTasks(r.Context(), "contact")
	page.ClientTasks.Current = "location"
	var body bytes.Buffer
	if b.templates().ExecuteTemplate(&body, "repositories.html", page) != nil {
		b.render(w, r, http.StatusServiceUnavailable, "unavailable", "", "")
		return
	}
	if !b.foundation.repositoriesReady(r.Context()) {
		http.NotFound(w, r)
		return
	}
	if b.stillSignedIn(w, r, client) {
		b.writeRequestDocument(w, r, status, &body, client.snapshot, client.workspace)
	}
}

func (b *browser) repositoriesFrame(r *http.Request, token string) repositoriesPage {
	page := repositoriesPage{pageData: b.data(r, "repositories", "", token), Settings: repository.SettingsPath}
	page.Title, page.Intro = page.Words("Connect a GitHub repository", "Forbind et GitHub-repository"), ""
	return page
}

// namedRepositories asks GitHub for the names, because an owner can change them. A connection
// without a name still shows, so that it can always be ended.
func (b *browser) namedRepositories(ctx context.Context, stored []customerRepository) []connectedRepository {
	ctx, cancel := context.WithTimeout(ctx, repositoryNamesTime)
	defer cancel()
	type installation struct{ id, owner int64 }
	numbers := map[installation][]int64{}
	for _, one := range stored {
		from := installation{one.InstallationID, one.OwnerID}
		numbers[from] = append(numbers[from], one.RepositoryID)
	}
	// GitHub gets a key for the names, and handing that back may outlast the page's own time.
	answers := make(chan map[int64]string, len(numbers))
	go func() {
		defer close(answers)
		for from, ids := range numbers {
			if ctx.Err() != nil {
				return
			}
			// Without an answer the page shows the number instead.
			found, _ := b.foundation.repositories.Names(ctx, from.id, from.owner, ids)
			answers <- found
		}
	}()
	names := map[int64]string{}
	for waiting := true; waiting; {
		select {
		case found, more := <-answers:
			for id, name := range found {
				names[id] = name
			}
			waiting = more
		case <-ctx.Done():
			waiting = false
		}
	}
	shown := make([]connectedRepository, 0, len(stored))
	for _, one := range stored {
		shown = append(shown, connectedRepository{ID: one.RepositoryID, Name: names[one.RepositoryID]})
	}
	slices.SortStableFunc(shown, func(a, b connectedRepository) int { return cmp.Compare(a.Name, b.Name) })
	return shown
}

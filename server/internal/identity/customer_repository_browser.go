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
	"strings"
	"time"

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
	// Settings reads the one settings file with a token scoped to the connected repository.
	Settings(ctx context.Context, connected repository.Connection) ([]byte, bool, error)
	// Metadata reads one connected repository's name and optional homepage.
	Metadata(ctx context.Context, connected repository.Connection) (repository.Metadata, error)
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
	ID         int64
	Name       string // empty when GitHub doesn't tell it now
	connection customerRepository
}

type repositoryStarterForm struct {
	Repository, Title, Product, Address string
	File                                string
	Invalid                             bool
}

type repositoriesPage struct {
	pageData
	Settings     string
	Problem      repositoryProblem
	Connected    []connectedRepository
	CanWriteFile bool
	CanPreview   bool
	Starter      repositoryStarterForm
	Preview      *repositoryRequestPreview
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
	visit := repositoryVisit{repositoryScope: newRepositoryScope(client.principal), Value: secret(), Account: account, Install: install, Lang: d.Lang}
	if err := b.keepForRepository(r.Context(), &client, repositoryVisitKey, visit); err != nil {
		b.endRepositoryChange(w, r, err)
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
	client, ok := b.repositoryClient(w, r)
	if !ok {
		return
	}
	var visit repositoryVisit
	found := client.kept(b, repositoryVisitKey, &visit)
	if visit.Lang != "" {
		r = withLanguage(r, visit.Lang)
	}
	// Used up for good before anything else, also when the rest of this request fails.
	if found {
		if err := b.keepForRepository(r.Context(), &client, repositoryVisitKey, nil); err != nil {
			b.endRepositoryChange(w, r, err)
			return
		}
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
	if err := b.keepForRepository(r.Context(), &client, repositoryChoicesKey, repositoryChoices{newRepositoryScope(client.principal), choices}); err != nil {
		b.endRepositoryChange(w, r, err)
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
	type answer struct {
		choices []repository.Choice
		err     error
	}
	// An authorization that GitHub has made is always handed back, and that may outlast the
	// person's wait.
	answers := make(chan answer, 1)
	go func() {
		if visit.Install {
			choices, err := b.foundation.repositories.Choices(ctx, query.Get("code"), account, installation)
			answers <- answer{choices, err}
			return
		}
		choices, err := b.foundation.repositories.AllChoices(ctx, query.Get("code"), account)
		answers <- answer{choices, err}
	}()
	select {
	case got := <-answers:
		if errors.Is(got.err, repository.StepNotInstalled) {
			return nil, repositoryNotInstalled
		}
		if got.err != nil {
			return nil, repositoryUnconfirmed
		}
		if len(got.choices) == 0 {
			return nil, repositoryNoneToChoose
		}
		return got.choices, ""
	case <-ctx.Done():
		return nil, repositoryNoAnswer
	}
}

// stillSignedIn runs after every wait for another service, because the person may have signed out
// in the meantime.
func (b *browser) stillSignedIn(w http.ResponseWriter, r *http.Request, client repositoryClient) bool {
	if b.durableSnapshotAllowed(r.Context(), client.snapshot, client.workspace, "client", b.foundation.pool) {
		return true
	}
	b.render(w, r, http.StatusForbidden, "error", "", "")
	return false
}

func (b *browser) chooseRepository(w http.ResponseWriter, r *http.Request) {
	client, ok := b.repositoryClient(w, r)
	if !ok {
		return
	}
	choices, ok := b.confirmedRepositories(client)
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
	choices, ok := b.confirmedRepositories(client)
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
		err = b.keepForRepository(r.Context(), &client, repositoryChoicesKey, nil)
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

// keepForRepository stores something for this trip in the person's session, never in the page. Nil
// removes it. It is the only way this page changes a session. It replaces the exact session that the
// request started with, so one that was signed out or used by another request meanwhile stays as it is.
func (b *browser) keepForRepository(ctx context.Context, client *repositoryClient, key string, value any) error {
	deadline, values, err := b.sessions.Codec.Decode(client.snapshot.data)
	if err != nil {
		return err
	}
	if value == nil {
		delete(values, key)
	} else if values[key], err = json.Marshal(value); err != nil {
		return err
	}
	data, err := b.sessions.Codec.Encode(deadline, values)
	if err != nil {
		return err
	}
	saved, err := b.foundation.pool.Exec(ctx, `UPDATE portal_sessions SET data=$3
 WHERE token=$1 AND data=$2 AND expiry>clock_timestamp()`, client.snapshot.key, client.snapshot.data, data)
	if err != nil {
		return err
	}
	if saved.RowsAffected() != 1 {
		return ErrDenied
	}
	client.snapshot.data = data
	return nil
}

// kept reads what an earlier request stored.
func (c repositoryClient) kept(b *browser, key string, value any) bool {
	_, values, err := b.sessions.Codec.Decode(c.snapshot.data)
	stored, ok := values[key].([]byte)
	return err == nil && ok && json.Unmarshal(stored, value) == nil
}

func (b *browser) confirmedRepositories(client repositoryClient) ([]repository.Choice, bool) {
	var confirmed repositoryChoices
	if !client.kept(b, repositoryChoicesKey, &confirmed) || !confirmed.current(client.principal, time.Now()) {
		return nil, false
	}
	return confirmed.Repositories, true
}

func (b *browser) renderRepositories(w http.ResponseWriter, r *http.Request, client repositoryClient, status int, problem repositoryProblem) {
	page, ok := b.connectedRepositoriesFrame(w, r, client)
	if !ok {
		return
	}
	page.Problem = problem
	// Anything that isn't a number asks about nothing.
	page.Disconnecting, _ = strconv.ParseInt(r.URL.Query().Get("disconnect"), 10, 64)
	b.writeRepositories(w, r, client, status, page)
}

func (b *browser) connectedRepositoriesFrame(w http.ResponseWriter, r *http.Request, client repositoryClient) (repositoriesPage, bool) {
	stored, err := b.foundation.connectedRepositories(r.Context(), client.principal, client.workspace)
	if err != nil {
		b.render(w, r, http.StatusServiceUnavailable, "unavailable", "", "")
		return repositoriesPage{}, false
	}
	page := b.repositoriesFrame(r, nosurf.Token(r))
	page.Connected = b.namedRepositories(r.Context(), stored)
	page.CanWriteFile = slices.ContainsFunc(page.Connected, func(repo connectedRepository) bool { return repo.Name != "" })
	return page, true
}

func (b *browser) prepareRepositoryApplicationFile(w http.ResponseWriter, r *http.Request) {
	client, ok := b.repositoryClient(w, r)
	if !ok {
		return
	}
	if !singleFormFields(r, "csrf_token", "lang", "repository", "title", "product", "address", "intent") {
		b.render(w, r, http.StatusBadRequest, "error", "", "")
		return
	}
	intent := r.PostForm.Get("intent")
	if intent != "" && intent != "suggest" {
		b.render(w, r, http.StatusBadRequest, "error", "", "")
		return
	}
	page, ok := b.connectedRepositoriesFrame(w, r, client)
	if !ok {
		return
	}
	form := repositoryStarterForm{
		Repository: r.PostForm.Get("repository"), Title: r.PostForm.Get("title"),
		Product: r.PostForm.Get("product"), Address: r.PostForm.Get("address"),
	}
	at := slices.IndexFunc(page.Connected, func(repo connectedRepository) bool {
		return repo.Name != "" && strconv.FormatInt(repo.ID, 10) == form.Repository
	})
	if at < 0 {
		b.render(w, r, http.StatusBadRequest, "error", "", "")
		return
	}
	chosen := page.Connected[at]
	if intent == "suggest" {
		b.suggestRepositoryFileFields(w, r, client, page, chosen.connection, form)
		return
	}
	name := chosen.Name
	if strings.TrimSpace(form.Title) == "" {
		_, form.Title, _ = strings.Cut(name, "/")
	}
	file, err := repositoryStarterFile(name, form.Title, form.Product, form.Address)
	status := http.StatusOK
	if err != nil {
		form.Invalid = true
		status = http.StatusBadRequest
	}
	form.File = file
	page.Starter = form
	b.writeRepositories(w, r, client, status, page)
}

// suggestRepositoryFileFields leaves the form editable and prepares no file.
func (b *browser) suggestRepositoryFileFields(w http.ResponseWriter, r *http.Request, client repositoryClient, page repositoriesPage, connected customerRepository, form repositoryStarterForm) {
	if !b.stillSignedIn(w, r, client) {
		return
	}
	app := b.foundation.repositories
	if connected.AppID != app.AppID() {
		b.render(w, r, http.StatusBadRequest, "error", "", "")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), repositoryNamesTime)
	defer cancel()
	answer := make(chan repository.Metadata, 1)
	go func() {
		metadata, err := app.Metadata(ctx, repository.Connection{
			Installation: connected.InstallationID, Owner: connected.OwnerID, ID: connected.RepositoryID,
		})
		if err == nil {
			answer <- metadata
		}
		close(answer)
	}()
	select {
	case metadata := <-answer:
		if form.Title == "" && validRequestText(metadata.Title, maxApplicationTitle, false) {
			form.Title = metadata.Title
		}
		if form.Address == "" && validApplicationAddress(metadata.Homepage) {
			form.Address = metadata.Homepage
		}
	case <-ctx.Done():
	}

	current, err := b.foundation.connectedRepositories(r.Context(), client.principal, client.workspace)
	if err != nil {
		b.render(w, r, http.StatusServiceUnavailable, "unavailable", "", "")
		return
	}
	if !slices.Contains(current, connected) {
		b.render(w, r, http.StatusBadRequest, "error", "", "")
		return
	}
	page.Starter = form
	b.writeRepositories(w, r, client, http.StatusOK, page)
}

func (b *browser) renderRepositoryChoices(w http.ResponseWriter, r *http.Request, client repositoryClient, status int, choices []repository.Choice, problem repositoryProblem) {
	page := b.repositoriesFrame(r, nosurf.Token(r))
	page.Choosing, page.Choices, page.Problem = true, choices, problem
	b.writeRepositories(w, r, client, status, page)
}

func (b *browser) writeRepositories(w http.ResponseWriter, r *http.Request, client repositoryClient, status int, page repositoriesPage) {
	page.ClientTasks = b.clientTasks(r.Context(), "contact")
	page.ClientTasks.Current = "location"
	page.CanPreview = len(page.Connected) > 0 && b.foundation.requestsReady(r.Context())
	var body bytes.Buffer
	if b.templates().ExecuteTemplate(&body, "repositories.html", page) != nil {
		b.render(w, r, http.StatusServiceUnavailable, "unavailable", "", "")
		return
	}
	if !b.foundation.repositoriesReady(r.Context()) {
		http.NotFound(w, r)
		return
	}
	if page.Preview != nil && !b.repositoryPreviewCurrent(r.Context(), client.principal, client.workspace, page.Preview.Source) {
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
		shown = append(shown, connectedRepository{ID: one.RepositoryID, Name: names[one.RepositoryID], connection: one})
	}
	slices.SortStableFunc(shown, func(a, b connectedRepository) int { return cmp.Compare(a.Name, b.Name) })
	return shown
}

// Package customerapp joins our public GitHub App with the directory of customers' sign-ins.
package customerapp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/devantler-tech/business-site/server/internal/repository"
	"github.com/devantler-tech/business-site/server/internal/zitadel"
)

// shortestWebhookSecret keeps a placeholder from being accepted as the shared secret.
const shortestWebhookSecret = 32

// ErrSettings is the entire diagnostic, because the settings hold secrets.
var ErrSettings = errors.New("customer GitHub App: settings are incomplete")

// slug is the App's name in GitHub's addresses.
var slug = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Settings are everything about the App. One file holds all of it, so that a new key and the
// App it belongs to always change together.
type Settings struct {
	AppID         int64  `json:"appId"`
	ClientID      string `json:"clientId"`
	Slug          string `json:"slug"`
	PrivateKey    string `json:"privateKey"`
	ClientSecret  string `json:"clientSecret"`
	WebhookSecret string `json:"webhookSecret"`
	// SignInProvider is the ID of the GitHub sign-in in ZITADEL.
	SignInProvider string `json:"signInProvider"`
}

// App is what the portal's page for repositories needs.
type App struct {
	*repository.App
	settings  Settings
	signIn    repository.SignIn
	directory *zitadel.Client
}

// New returns the App. api and signIn are the addresses of GitHub's API and of its sign-in.
func New(settings Settings, api, signIn string, directory *zitadel.Client) (*App, error) {
	if settings.AppID <= 0 || !slug.MatchString(settings.Slug) || settings.ClientSecret == "" ||
		len(settings.WebhookSecret) < shortestWebhookSecret || settings.SignInProvider == "" || directory == nil {
		return nil, ErrSettings
	}
	app, err := repository.New(api, settings.ClientID, []byte(settings.PrivateKey), nil)
	if err != nil {
		return nil, ErrSettings
	}
	return &App{App: app, settings: settings, directory: directory,
		signIn: repository.SignIn{Origin: signIn, Secret: settings.ClientSecret}}, nil
}

// AppID is the App's number on GitHub.
func (a *App) AppID() int64 { return a.settings.AppID }

// InstallPage is the address of GitHub's install page. GitHub sends value back with the person.
func (a *App) InstallPage(value string) string {
	return a.signIn.Origin + "/apps/" + a.settings.Slug + "/installations/new?" + url.Values{"state": {value}}.Encode()
}

// SignInPage is the address where GitHub confirms the person without an installation.
func (a *App) SignInPage(value string) string {
	return a.signIn.Origin + "/login/oauth/authorize?" + url.Values{"client_id": {a.settings.ClientID}, "state": {value}}.Encode()
}

// Account is the number of the GitHub account that is linked to this sign-in, or 0 without one.
func (a *App) Account(ctx context.Context, subject string) (int64, error) {
	user := customeridentity.DexUser(subject, customeridentity.ZitadelConnectorID)
	if user == "" {
		// This sign-in isn't in ZITADEL, so no GitHub account can be linked to it.
		return 0, nil
	}
	account, err := a.directory.GitHubAccount(ctx, user, a.settings.SignInProvider)
	if errors.Is(err, zitadel.ErrNoGitHubAccount) {
		return 0, nil
	}
	return account, err
}

// Choices are the repositories that GitHub confirms for this person.
func (a *App) Choices(ctx context.Context, code string, person, installation int64) ([]repository.Choice, error) {
	return a.App.Choices(ctx, a.signIn, code, person, installation)
}

// AllChoices are the repositories of every installation that GitHub confirms for this person.
func (a *App) AllChoices(ctx context.Context, code string, person int64) ([]repository.Choice, error) {
	return a.App.AllChoices(ctx, a.signIn, code, person)
}

// Message is what GitHub sent about an installation, once its signature is checked.
func (a *App) Message(body io.Reader, headers http.Header) (repository.InstallationWebhook, error) {
	return repository.ReadInstallationWebhook(body, headers, []byte(a.settings.WebhookSecret))
}

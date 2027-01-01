// Package repository reaches a customer's repository through the App that the
// customer installed. Every operation gets a token of its own for one repository, and the
// token is revoked before the operation returns. No caller ever receives a token.
package repository

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const (
	// SettingsPath is the only file that the settings token can read.
	SettingsPath = ".github/devantler-tech.yaml"
	// maxSettings is what the portal's reader of this file accepts.
	maxSettings = 16 << 10
)

// StepError names the step that failed, and nothing about a repository, a customer or a token.
type StepError string

func (e StepError) Error() string { return "repository access: " + string(e) }

const (
	// StepSetup means that the App's settings can't be used.
	StepSetup StepError = "setup"
	// StepInstallation means that the installation is gone, is paused or belongs to somebody else.
	StepInstallation StepError = "installation"
	// StepToken means that GitHub gave no token, or one that reaches something else.
	StepToken StepError = "token"
	// StepFile means that the settings file can't be read. A missing file is no error.
	StepFile StepError = "file"
	// StepMetadata means that the repository's metadata can't be read or verified.
	StepMetadata StepError = "metadata"
	// StepRevoke means that the token may still work, so what it read is thrown away.
	StepRevoke StepError = "revoke"
)

// Connection is a customer's repository as it was connected. GitHub's numbers stay the same
// when a repository gets a new name. A transfer to another owner needs a new connection.
type Connection struct{ Installation, Owner, ID int64 }

var fullName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9_.-]{1,100}$`)

type account struct {
	ID int64 `json:"id"`
}

type installation struct {
	ID          int64           `json:"id"`
	Account     account         `json:"account"`
	Client      string          `json:"client_id"`
	SuspendedAt json.RawMessage `json:"suspended_at"`
}

type grant struct {
	Token        string            `json:"token"`
	Permissions  map[string]string `json:"permissions"`
	Selection    string            `json:"repository_selection"`
	Files        []string          `json:"single_file_paths"`
	File         string            `json:"single_file"`
	Repositories []struct {
		ID       int64   `json:"id"`
		FullName string  `json:"full_name"`
		Owner    account `json:"owner"`
	} `json:"repositories"`
}

func (g *grant) keepToken(raw []byte) { *g = grant{Token: received(raw, "token")} }

// Settings returns the repository's settings file from its default branch. found is false
// when the repository has none. The content is the customer's and still has to be checked.
func (a *App) Settings(ctx context.Context, connected Connection) (content []byte, found bool, err error) {
	number, err := a.checkInstallation(ctx, connected)
	if err != nil {
		return nil, false, err
	}
	given, status, err := a.token(ctx, number, []int64{connected.ID}, "single_file")
	if !credential(given.Token) {
		return nil, false, StepToken
	}
	defer func() {
		if !a.revoke(ctx, given.Token) {
			content, found, err = nil, false, StepRevoke
		} else if err == nil && ctx.Err() != nil {
			content, found, err = nil, false, StepFile
		}
	}()
	if err != nil || status != http.StatusCreated || !given.onlySettings(connected) {
		return nil, false, StepToken
	}
	return a.settingsFile(ctx, given)
}

func (a *App) checkInstallation(ctx context.Context, connected Connection) (string, error) {
	if connected.Installation <= 0 || connected.Owner <= 0 || connected.ID <= 0 {
		return "", StepInstallation
	}
	number := strconv.FormatInt(connected.Installation, 10)
	var installed installation
	if status, err := a.asApp(ctx, http.MethodGet, "/app/installations/"+number, nil, &installed); err != nil || status != http.StatusOK ||
		installed.ID != connected.Installation || installed.Account.ID != connected.Owner || !absent(installed.SuspendedAt) {
		return "", StepInstallation
	}
	return number, nil
}

func (a *App) token(ctx context.Context, installation string, repositories []int64, permission string) (grant, int, error) {
	var given grant
	status, err := a.requestToken(ctx, installation, repositories, permission, &given)
	return given, status, err
}

// requestToken waits for the answer also when the caller gives up. Otherwise a token
// that GitHub just made would be lost here and stay valid for an hour.
func (a *App) requestToken(ctx context.Context, installation string, repositories []int64, permission string, answer any) (int, error) {
	return a.asApp(context.WithoutCancel(ctx), http.MethodPost, "/app/installations/"+installation+"/access_tokens", map[string]any{
		"repository_ids": repositories,
		"permissions":    map[string]string{permission: "read"},
	}, answer)
}

// reads compares what GitHub gave with what was asked for, so that a wider token is never
// used. GitHub adds the right to see a repository's name and number to every token.
func (g grant) reads(permission string) bool {
	for name, level := range g.Permissions {
		if level != "read" || (name != permission && name != "metadata") {
			return false
		}
	}
	return g.Permissions[permission] == "read" && g.Selection == "selected"
}

func (g grant) onlySettings(connected Connection) bool {
	files := g.Files
	if len(files) == 0 {
		files = []string{g.File}
	}
	return g.reads("single_file") && len(files) == 1 && files[0] == SettingsPath && len(g.Repositories) == 1 &&
		g.Repositories[0].ID == connected.ID && g.Repositories[0].Owner.ID == connected.Owner &&
		fullName.MatchString(g.Repositories[0].FullName)
}

func (a *App) settingsFile(ctx context.Context, given grant) ([]byte, bool, error) {
	owner, name, _ := strings.Cut(given.Repositories[0].FullName, "/")
	var file struct {
		Type     string `json:"type"`
		Path     string `json:"path"`
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
		Size     int    `json:"size"`
	}
	status, err := a.call(ctx, http.MethodGet, "/repos/"+owner+"/"+url.PathEscape(name)+"/contents/"+SettingsPath,
		"Bearer "+given.Token, nil, &file)
	if err == nil && status == http.StatusNotFound {
		return nil, false, nil
	}
	if err != nil || status != http.StatusOK || file.Type != "file" || file.Path != SettingsPath ||
		file.Encoding != "base64" || file.Size > maxSettings {
		return nil, false, StepFile
	}
	content, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(file.Content, "\n", ""))
	if err != nil || len(content) != file.Size {
		return nil, false, StepFile
	}
	return content, true, nil
}

func absent(value json.RawMessage) bool { return len(value) == 0 || string(value) == "null" }

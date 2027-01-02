package repository

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

// Metadata holds the repository's name and optional homepage as reported by GitHub.
// The caller validates these values before using them in a settings file.
type Metadata struct {
	Title    string
	Homepage string
}

// Metadata reads one connected repository using a token limited to its metadata.
func (a *App) Metadata(ctx context.Context, connected Connection) (metadata Metadata, err error) {
	number, err := a.checkInstallation(ctx, connected)
	if err != nil || ctx.Err() != nil {
		return Metadata{}, StepInstallation
	}
	given, status, err := a.metadataToken(ctx, number, connected.ID)
	if !credential(given.Token) {
		return Metadata{}, StepToken
	}
	defer func() {
		if !a.revoke(ctx, given.Token) {
			metadata, err = Metadata{}, StepRevoke
		} else if err == nil && ctx.Err() != nil {
			metadata, err = Metadata{}, StepMetadata
		}
	}()
	if err != nil || ctx.Err() != nil || status != http.StatusCreated || !given.reads("metadata") || len(given.Repositories) != 1 {
		return Metadata{}, StepToken
	}
	selected := given.Repositories[0]
	_, name, _ := strings.Cut(selected.FullName, "/")
	if selected.ID != connected.ID || selected.Owner.ID != connected.Owner ||
		!fullName.MatchString(selected.FullName) || name == "." || name == ".." {
		return Metadata{}, StepToken
	}
	var info struct {
		ID       int64   `json:"id"`
		Owner    account `json:"owner"`
		Name     string  `json:"name"`
		Homepage string  `json:"homepage"`
	}
	status, err = a.call(ctx, http.MethodGet, "/repos/"+selected.FullName, "Bearer "+given.Token, nil, &info)
	if err != nil || status != http.StatusOK || info.ID != connected.ID || info.Owner.ID != connected.Owner || info.Name != name {
		return Metadata{}, StepMetadata
	}
	return Metadata{Title: info.Name, Homepage: info.Homepage}, nil
}

type metadataGrant struct {
	grant
	Message string `json:"message"`
}

// metadataToken recovers a token even when the grant is incomplete or returned with an error status.
func (a *App) metadataToken(ctx context.Context, installation string, repository int64) (metadataGrant, int, error) {
	var raw responseBody
	status, err := a.requestToken(ctx, installation, []int64{repository}, "metadata", &raw)
	var given metadataGrant
	if err == nil {
		err = json.Unmarshal(raw, &given)
	}
	if err != nil {
		given.keepToken(raw)
	}
	return given, status, err
}

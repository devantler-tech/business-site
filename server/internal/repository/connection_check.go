package repository

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"
)

const repositoryUnavailable = "There is at least one repository that does not exist or is not accessible to the parent installation."

// VerifyIdentity proves that the configured credentials authenticate as the expected App.
func (a *App) VerifyIdentity(ctx context.Context, appID int64) error {
	if appID <= 0 {
		return StepSetup
	}
	var app struct {
		ID       int64           `json:"id"`
		ClientID json.RawMessage `json:"client_id"`
	}
	status, err := a.asApp(ctx, http.MethodGet, "/app", nil, &app)
	if err != nil || ctx.Err() != nil || status != http.StatusOK || app.ID != appID {
		return StepSetup
	}
	if app.ClientID != nil {
		var client string
		if json.Unmarshal(app.ClientID, &client) != nil || client != a.client {
			return StepSetup
		}
	}
	return nil
}

// ConnectionActive checks whether one connected repository is still accessible.
// The caller must first verify the App with VerifyIdentity. False with no error
// means GitHub confirmed that the connection is unavailable.
func (a *App) ConnectionActive(ctx context.Context, appID int64, connected Connection) (bool, error) {
	if appID <= 0 {
		return false, StepSetup
	}
	if connected.Installation <= 0 || connected.Owner <= 0 || connected.ID <= 0 {
		return false, StepInstallation
	}
	number := strconv.FormatInt(connected.Installation, 10)
	active, err := a.connectionInstallation(ctx, appID, number, connected)
	if err != nil || !active {
		return false, err
	}
	return a.connectionRepository(ctx, number, connected)
}

func (a *App) connectionInstallation(ctx context.Context, appID int64, number string, connected Connection) (bool, error) {
	var raw responseBody
	status, err := a.asApp(ctx, http.MethodGet, "/app/installations/"+number, nil, &raw)
	if err != nil || ctx.Err() != nil {
		return false, StepInstallation
	}
	var missing struct{ Message string }
	if status == http.StatusNotFound && json.Unmarshal(raw, &missing) == nil && missing.Message == "Not Found" {
		return false, nil
	}
	var installed struct {
		ID          int64           `json:"id"`
		AppID       int64           `json:"app_id"`
		Account     account         `json:"account"`
		SuspendedAt json.RawMessage `json:"suspended_at"`
	}
	var suspendedAt *time.Time
	if status != http.StatusOK || json.Unmarshal(raw, &installed) != nil ||
		installed.ID != connected.Installation || installed.AppID <= 0 || installed.Account.ID <= 0 ||
		json.Unmarshal(installed.SuspendedAt, &suspendedAt) != nil || (suspendedAt != nil && suspendedAt.IsZero()) {
		return false, StepInstallation
	}
	return installed.AppID == appID && installed.Account.ID == connected.Owner && suspendedAt == nil, nil
}

func (a *App) connectionRepository(ctx context.Context, number string, connected Connection) (active bool, err error) {
	var raw responseBody
	status, err := a.requestToken(ctx, number, []int64{connected.ID}, "metadata", &raw)
	var given struct {
		grant
		Message string `json:"message"`
	}
	if err == nil {
		err = json.Unmarshal(raw, &given)
	}
	if err != nil {
		given.keepToken(raw)
	}
	issued := credential(given.Token)
	if issued {
		defer func() {
			if !a.revoke(ctx, given.Token) {
				active, err = false, StepRevoke
			} else if err == nil && ctx.Err() != nil {
				active, err = false, StepToken
			}
		}()
	}
	if err != nil || ctx.Err() != nil {
		return false, StepToken
	}
	// This response can identify the unavailable repository because the request
	// named exactly one ID.
	if status == http.StatusUnprocessableEntity && given.Token == "" && given.Message == repositoryUnavailable {
		return false, nil
	}
	if status != http.StatusCreated || !issued || !given.reads("metadata") || len(given.Repositories) != 1 {
		return false, StepToken
	}
	repo := given.Repositories[0]
	if repo.ID != connected.ID || repo.Owner.ID != connected.Owner {
		return false, StepToken
	}
	return true, nil
}

package identity

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/devantler-tech/business-site/server/internal/repository"
)

type repositoryPreviewSource struct {
	Connection  repository.Connection
	AppID       int64
	ConnectedAt time.Time
}

type repositoryRequestPreview struct {
	Source  repositoryPreviewSource
	Choices []internalApplication
	Problem string
}

func (s *Foundation) repositoryPreviewSource(ctx context.Context, p Principal, workspace string, id int64) (repositoryPreviewSource, error) {
	var source repositoryPreviewSource
	err := s.pool.QueryRow(ctx, `SELECT installation_id,owner_id,repository_id,app_id,connected_at
 FROM portal_repository_connections WHERE client_id=$3 AND repository_id=$5 AND `+repositoryMember,
		p.issuer, p.subject, workspace, p.membershipIncarnation, id).Scan(
		&source.Connection.Installation, &source.Connection.Owner, &source.Connection.ID, &source.AppID, &source.ConnectedAt,
	)
	return source, err
}

// Recheck the selected connection after GitHub and after preparing the private response.
// Ending and reconnecting a repository starts a different connection, even with the same IDs.
func (b *browser) repositoryPreviewCurrent(ctx context.Context, p Principal, workspace string, source repositoryPreviewSource) bool {
	if !b.foundation.repositoriesReady(ctx) || !b.foundation.requestsReady(ctx) {
		return false
	}
	current, err := b.foundation.repositoryPreviewSource(ctx, p, workspace, source.Connection.ID)
	return err == nil && current.AppID == source.AppID && current.Connection == source.Connection &&
		current.ConnectedAt.Equal(source.ConnectedAt)
}

func (b *browser) previewRepositoryRequest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !b.foundation.repositoriesReady(ctx) || !b.foundation.requestsReady(ctx) {
		http.NotFound(w, r)
		return
	}
	client, ok := b.repositoryClient(w, r)
	if !ok {
		return
	}
	if !singleFormFields(r, "csrf_token", "lang", "repository", "application") {
		b.render(w, r, http.StatusBadRequest, "error", "", "")
		return
	}
	id, err := strconv.ParseInt(r.PostForm.Get("repository"), 10, 64)
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	source, err := b.foundation.repositoryPreviewSource(ctx, client.principal, client.workspace, id)
	if err != nil || source.AppID != b.foundation.repositories.AppID() {
		http.NotFound(w, r)
		return
	}
	b.readRepositoryRequestPreview(w, r, client, source)
}

func (b *browser) readRepositoryRequestPreview(w http.ResponseWriter, r *http.Request, client repositoryClient, source repositoryPreviewSource) {
	read, cancel := context.WithTimeout(r.Context(), repositoryAnswerTime)
	raw, found, err := b.foundation.repositories.Settings(read, source.Connection)
	cancel()
	if !b.repositoryPreviewCurrent(r.Context(), client.principal, client.workspace, source) {
		http.NotFound(w, r)
		return
	}

	preview := repositoryRequestPreview{Source: source}
	if err == nil && found {
		var invalid error
		preview.Choices, invalid = parseApplicationFile("", raw)
		if invalid != nil {
			preview.Problem = invalid.Error()
		}
	}
	key := r.PostForm.Get("application")
	if key == "" && len(preview.Choices) == 1 {
		key = preview.Choices[0].Key
	}
	if index := slices.IndexFunc(preview.Choices, func(app internalApplication) bool { return app.Key == key }); index >= 0 {
		app := preview.Choices[index]
		draft := projectRequest{Key: secret(), Title: app.Title, Product: app.Product, Brief: app.Address}
		ctx, cancelRender := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancelRender()
		b.renderRequestDraft(w, r.WithContext(ctx), http.StatusOK, draft, "", requestInputErrors{}, client.snapshot, &source)
		return
	}
	page, ok := b.connectedRepositoriesFrame(w, r, client)
	if ok {
		page.Preview = &preview
		b.writeRepositories(w, r, client, http.StatusOK, page)
	}
}

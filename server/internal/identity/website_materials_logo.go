package identity

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/devantler-tech/business-site/server/internal/picture"
	"github.com/jackc/pgx/v5"
)

const websiteLogoUploadLimit = 2 * 1024 * 1024

func websiteLogoFromForm(r *http.Request) ([]byte, error) {
	if r.MultipartForm == nil || !singleFormFields(r, "csrf_token", "lang") || len(r.PostForm) != 2 {
		return nil, picture.ErrUnknown
	}
	files := r.MultipartForm.File["logo"]
	if len(r.MultipartForm.File) != 1 || len(files) != 1 {
		return nil, picture.ErrUnknown
	}
	if files[0].Size > websiteLogoUploadLimit {
		return nil, picture.ErrLarge
	}
	file, err := files[0].Open()
	if err != nil {
		return nil, picture.ErrUnknown
	}
	defer func() { _ = file.Close() }()
	input, err := io.ReadAll(io.LimitReader(file, websiteLogoUploadLimit+1))
	if err != nil {
		return nil, picture.ErrUnknown
	}
	if len(input) > websiteLogoUploadLimit {
		return nil, picture.ErrLarge
	}
	return picture.PublishLogo(input)
}

func (s *Foundation) saveWebsiteLogo(ctx context.Context, p Principal, id string, logo []byte, check workResponseCheck) error {
	tx, client, err := s.beginServiceRequestAsViewer(ctx, p, id, s.websiteMaterialsReady)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	tag, err := tx.Exec(ctx, websiteMaterialsOrder+`INSERT INTO portal_website_materials(order_id,revision,business,services,contact,other,logo)
 SELECT id,$3,'','','','',$4 FROM materials_order
 ON CONFLICT (order_id) DO UPDATE SET logo=excluded.logo`, id, client, secret(), logo)
	if err != nil {
		return errTriageStorage
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return s.finishWebsiteMaterials(ctx, p, tx, id, client, check)
}

func (b *browser) submitWebsiteLogo(w http.ResponseWriter, r *http.Request) {
	b.websiteMaterialsDecision(w, r, b.saveWebsiteLogoForm)
}

func (b *browser) saveWebsiteLogoForm(ctx context.Context, w http.ResponseWriter, r *http.Request, id string, principal Principal, check workResponseCheck) {
	logo, err := websiteLogoFromForm(r)
	if errors.Is(err, picture.ErrLarge) {
		b.writeWebsiteMaterials(w, r, http.StatusBadRequest, "logo-large", nil, "")
		return
	}
	if err != nil {
		b.writeWebsiteMaterials(w, r, http.StatusBadRequest, "logo-invalid", nil, "")
		return
	}
	switch err := b.foundation.saveWebsiteLogo(ctx, principal, id, logo, check); {
	case err == nil:
		http.Redirect(w, r, b.visible("/portal/requests/"+id+"/materials")+"?lang="+language(r)+"&logo=saved", http.StatusSeeOther)
	case errors.Is(err, pgx.ErrNoRows):
		http.NotFound(w, r)
	default:
		b.triageError(w, r, err)
	}
}

func (b *browser) showWebsiteLogo(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ctx, cancel, snapshot, client, ok := b.beginWebsiteEditor(w, r, id, b.foundation.websiteMaterialsReady)
	defer cancel()
	if !ok {
		return
	}
	var logo []byte
	err := b.foundation.pool.QueryRow(ctx, websiteMaterialsOrder+`SELECT m.logo FROM materials_order o
 JOIN portal_website_materials m ON m.order_id=o.id WHERE m.logo IS NOT NULL`, id, client).Scan(&logo)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		err = errTriageStorage
	}
	if b.websiteEditorReadFailed(w, r, err) {
		return
	}
	if b.websiteEditorReadFailed(w, r, requireWebsiteMaterials(ctx, b.foundation.pool, id, client)) {
		return
	}
	if !b.foundation.websiteMaterialsReady(ctx) ||
		!b.durableSnapshotAllowed(ctx, snapshot, client, "client", b.foundation.pool) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(logo)
}

// An oversized body cannot be parsed for its CSRF token. Return only public
// format guidance, in the language selected in the form's action.
func writeLogoUploadTooLarge(w http.ResponseWriter, r *http.Request) {
	// cspell:words vælg
	message := "Choose a PNG or JPEG logo smaller than 2 MB."
	if language(r) == "da" {
		message = "Vælg et logo i PNG eller JPEG på under 2 MB."
	}
	http.Error(w, message, http.StatusRequestEntityTooLarge)
}

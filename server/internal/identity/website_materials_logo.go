package identity

import (
	"context"
	"errors"
	"net/http"

	"github.com/devantler-tech/business-site/server/internal/picture"
	"github.com/jackc/pgx/v5"
)

func websiteLogoFromForm(r *http.Request) ([]byte, error) {
	if r.MultipartForm == nil || !singleFormFields(r, "csrf_token", "lang") || len(r.PostForm) != 2 {
		return nil, picture.ErrUnknown
	}
	input, err := websiteUpload(r, "logo")
	if err != nil {
		return nil, err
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
	b.writeWebsitePicture(w, r, "image/png", `SELECT m.logo FROM materials_order o
 JOIN portal_website_materials m ON m.order_id=o.id WHERE m.logo IS NOT NULL`)
}

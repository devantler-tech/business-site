package identity

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/devantler-tech/business-site/server/internal/picture"
	"github.com/jackc/pgx/v5"
)

const (
	websitePhotosLimit           = 12
	websitePhotoDescriptionLimit = 150
)

// websitePhotoFile and websiteLogoFile follow websiteMaterialsOrder.
const (
	websitePhotoFile = `SELECT f.photo FROM materials_order o
 JOIN portal_website_photos f ON f.order_id=o.id WHERE f.id=$3`
	websiteLogoFile = `SELECT m.logo FROM materials_order o
 JOIN portal_website_materials m ON m.order_id=o.id WHERE m.logo IS NOT NULL`
)

var (
	errWebsitePhotosFull = errors.New("the website order has every photo it can hold")
	errWebsitePhotoGone  = errors.New("the website photo was removed")
)

type websitePhoto struct {
	ID, Description string
	// Problem says why the last change to this photo was refused.
	Problem string
}

type websitePhotosSection struct {
	Path string
	List []websitePhoto
	// New holds what was typed for a photo that was refused.
	New     websitePhoto
	Problem string
	Notice  string
	// ConfirmRemoval selects the saved photo whose confirmation is open.
	ConfirmRemoval string
	Full           bool
	Limit          int
	Side           int
}

func readWebsitePhotos(ctx context.Context, db newsQuery, order string) ([]websitePhoto, error) {
	rows, err := db.Query(ctx, `SELECT id,description,'' FROM portal_website_photos WHERE order_id=$1 ORDER BY added_at,id`, order)
	if err != nil {
		return nil, errTriageStorage
	}
	photos, err := pgx.CollectRows(rows, pgx.RowToStructByPos[websitePhoto])
	if err != nil {
		return nil, errTriageStorage
	}
	return photos, nil
}

// websitePhotosForPage puts a refused change beside the photo it belongs to, with the
// description the customer typed.
func websitePhotosForPage(r *http.Request, materialsPath, problem string, photos []websitePhoto) websitePhotosSection {
	section := websitePhotosSection{
		Path:  materialsPath + "/photos",
		List:  photos,
		Full:  len(photos) >= websitePhotosLimit,
		Limit: websitePhotosLimit,
		Side:  picture.PhotoSide,
	}
	refused, isPhoto := strings.CutPrefix(problem, "photo-")
	if !isPhoto {
		if photo := r.URL.Query().Get("remove-photo"); problem == "" && opaqueRequestID.MatchString(photo) {
			section.ConfirmRemoval = photo
		}
		if notice := r.URL.Query().Get("photo"); problem == "" && (notice == "saved" || notice == "removed") {
			section.Notice = notice
		}
		return section
	}
	section.Problem = refused
	for i := range section.List {
		if section.List[i].ID == r.PathValue("photo") {
			section.List[i].Problem, section.List[i].Description = refused, r.PostForm.Get("description")
			return section
		}
	}
	section.New = websitePhoto{Problem: refused, Description: r.PostForm.Get("description")}
	return section
}

// websitePhotoFromForm returns the photo and its description. The photo is empty when the
// customer changes only the description of a saved one.
func websitePhotoFromForm(r *http.Request, saved bool) (published []byte, description, problem string) {
	// A browser sends an empty field in place of a file when none was chosen.
	if r.MultipartForm == nil || !singleFormFields(r, "csrf_token", "lang", "description", "photo") || r.PostForm.Get("photo") != "" {
		return nil, "", "invalid"
	}
	typed := r.PostForm.Get("description")
	if !validRequestText(typed, websitePhotoDescriptionLimit, false) {
		return nil, "", "description"
	}
	description = strings.TrimSpace(typed)
	if saved && len(r.MultipartForm.File) == 0 {
		return nil, description, ""
	}
	input, err := websiteUpload(r, "photo")
	if err == nil {
		published, err = picture.PublishPhoto(input)
	}
	if errors.Is(err, picture.ErrLarge) {
		return nil, "", "large"
	}
	if err != nil {
		return nil, "", "invalid"
	}
	return published, description, ""
}

// lockWebsiteMaterials holds the order's materials until the transaction ends, so two
// uploads can't both take the last place.
func lockWebsiteMaterials(ctx context.Context, tx pgx.Tx, id, client string) (string, error) {
	var order string
	err := tx.QueryRow(ctx, websiteMaterialsOrder+`INSERT INTO portal_website_materials(order_id,revision,business,services,contact,other)
 SELECT id,$3,'','','','' FROM materials_order
 ON CONFLICT (order_id) DO UPDATE SET logo=portal_website_materials.logo RETURNING order_id`, id, client, secret()).Scan(&order)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", errTriageStorage
	}
	return order, err
}

// saveWebsitePhoto adds a photo when photo is empty, and changes that saved one otherwise.
func (s *Foundation) saveWebsitePhoto(ctx context.Context, p Principal, id, photo string, published []byte, description string, check workResponseCheck) error {
	tx, client, err := s.beginServiceRequestAsViewer(ctx, p, id, s.websiteMaterialsReady)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	order, err := lockWebsiteMaterials(ctx, tx, id, client)
	if err != nil {
		return err
	}
	refused, statement := errWebsitePhotoGone, `UPDATE portal_website_photos SET photo=coalesce($3,photo),description=$4 WHERE (id,order_id)=($1,$2)`
	if photo == "" {
		photo, refused = secret(), errWebsitePhotosFull
		statement = `INSERT INTO portal_website_photos(id,order_id,photo,description) SELECT $1,$2,$3::bytea,$4
 WHERE (SELECT count(*) FROM portal_website_photos WHERE order_id=$2)<$5`
	}
	args := []any{photo, order, published, description}
	if errors.Is(refused, errWebsitePhotosFull) {
		args = append(args, websitePhotosLimit)
	}
	tag, err := tx.Exec(ctx, statement, args...)
	if err != nil {
		return errTriageStorage
	}
	if tag.RowsAffected() != 1 {
		return refused
	}
	return s.finishWebsiteMaterials(ctx, p, tx, id, client, check)
}

// deleteWebsitePhoto also succeeds when the photo is already gone.
func (s *Foundation) deleteWebsitePhoto(ctx context.Context, p Principal, id, photo string, check workResponseCheck) error {
	tx, client, err := s.beginServiceRequestAsViewer(ctx, p, id, s.websiteMaterialsReady)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	if _, err := tx.Exec(ctx, websiteMaterialsOrder+`DELETE FROM portal_website_photos f USING materials_order o
 WHERE (f.id,f.order_id)=($3,o.id)`, id, client, photo); err != nil {
		return errTriageStorage
	}
	return s.finishWebsiteMaterials(ctx, p, tx, id, client, check)
}

func (b *browser) submitWebsitePhoto(w http.ResponseWriter, r *http.Request) {
	b.websitePhotoDecision(w, r, b.saveWebsitePhotoForm)
}

func (b *browser) removeWebsitePhoto(w http.ResponseWriter, r *http.Request) {
	b.websitePhotoDecision(w, r, b.removeWebsitePhotoForm)
}

func (b *browser) websitePhotoDecision(w http.ResponseWriter, r *http.Request, apply func(context.Context, http.ResponseWriter, *http.Request, string, Principal, workResponseCheck)) {
	if photo := r.PathValue("photo"); photo != "" && !opaqueRequestID.MatchString(photo) {
		http.NotFound(w, r)
		return
	}
	b.websiteMaterialsDecision(w, r, apply)
}

func (b *browser) saveWebsitePhotoForm(ctx context.Context, w http.ResponseWriter, r *http.Request, id string, principal Principal, check workResponseCheck) {
	photo := r.PathValue("photo")
	published, description, problem := websitePhotoFromForm(r, photo != "")
	if problem != "" {
		b.writeWebsiteMaterials(w, r, http.StatusBadRequest, "photo-"+problem, nil, "")
		return
	}
	b.finishWebsitePhoto(w, r, id, "saved", b.foundation.saveWebsitePhoto(ctx, principal, id, photo, published, description, check))
}

func (b *browser) removeWebsitePhotoForm(ctx context.Context, w http.ResponseWriter, r *http.Request, id string, principal Principal, check workResponseCheck) {
	if !singleFormFields(r, "csrf_token", "lang", "confirm") || len(r.PostForm) != 3 || r.PostForm.Get("confirm") != "yes" {
		b.render(w, r, http.StatusBadRequest, "error", "", "")
		return
	}
	b.finishWebsitePhoto(w, r, id, "removed", b.foundation.deleteWebsitePhoto(ctx, principal, id, r.PathValue("photo"), check))
}

func (b *browser) finishWebsitePhoto(w http.ResponseWriter, r *http.Request, id, notice string, err error) {
	switch {
	case err == nil:
		query := url.Values{"lang": {language(r)}, "photo": {notice}}
		http.Redirect(w, r, b.visible("/portal/requests/"+id+"/materials")+"?"+query.Encode()+"#materials-photos", http.StatusSeeOther)
	case errors.Is(err, pgx.ErrNoRows):
		http.NotFound(w, r)
	case errors.Is(err, errWebsitePhotosFull):
		b.writeWebsiteMaterials(w, r, http.StatusConflict, "photo-full", nil, "")
	case errors.Is(err, errWebsitePhotoGone):
		b.writeWebsiteMaterials(w, r, http.StatusConflict, "photo-gone", nil, "")
	default:
		b.triageError(w, r, err)
	}
}

func (b *browser) showWebsitePhoto(w http.ResponseWriter, r *http.Request) {
	b.writeWebsitePicture(w, r, "image/jpeg", websitePhotoFile, r.PathValue("photo"))
}

// writeWebsitePicture sends one saved picture of the order's materials to a member of its
// workspace. Everybody else gets the answer for a missing order.
func (b *browser) writeWebsitePicture(w http.ResponseWriter, r *http.Request, contentType, statement string, args ...any) {
	id := r.PathValue("id")
	ctx, cancel, snapshot, client, ok := b.beginWebsiteEditor(w, r, id, b.foundation.websiteMaterialsReady)
	defer cancel()
	if !ok {
		return
	}
	var saved []byte
	err := b.foundation.pool.QueryRow(ctx, websiteMaterialsOrder+statement, append([]any{id, client}, args...)...).Scan(&saved)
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
	w.Header().Set("Content-Type", contentType)
	_, _ = w.Write(saved)
}

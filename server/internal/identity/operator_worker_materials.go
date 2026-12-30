package identity

import (
	"context"
	"errors"
	"net/http"

	"github.com/devantler-tech/business-site/server/internal/workerapi"
	"github.com/jackc/pgx/v5"
)

// websiteLogoPicture names the logo where a photo has its identifier.
const websiteLogoPicture = "logo"

// heldMaterials reads something from the materials of the website order that the caller
// works on now. The caller names no order. Without an open window on a project the
// answer is a refusal, and read gets pgx.ErrNoRows from an order that has no materials.
func (s *Foundation) heldMaterials(ctx context.Context, p Principal, check workCheck, read func(context.Context, pgx.Tx, *workLease) error) error {
	ctx, cancel, call, err := s.beginWork(ctx, p, check)
	if err != nil {
		return err
	}
	defer cancel()
	_, err = call.attempt(ctx, func(tx pgx.Tx) (*workLease, error) {
		held, err := readWorkLease(ctx, tx, call.worker)
		if err != nil {
			return nil, err
		}
		if held == nil || held.Class != workProject {
			return nil, workLost
		}
		call.answerWhileHeld(ctx, held.Fence)
		if err := read(ctx, tx, held); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		// The window is returned so that one which ends meanwhile gets no answer.
		return held, nil
	})
	return err
}

// answerWhileHeld gives the answer of this call only while the caller still holds the window.
// The call can wait after its transaction, for its audit record, and its worker can give
// the order back meanwhile.
func (c workCall) answerWhileHeld(ctx context.Context, fence int64) {
	bound, _ := ctx.Value(operatorAuthorityKey{}).(*operatorAuthority)
	if bound == nil {
		return
	}
	current := bound.current
	bound.current = func(ctx context.Context, query privateResponseQuery) bool {
		if !current(ctx, query) {
			return false
		}
		held, err := readWorkLease(ctx, query, c.worker)
		return err == nil && held != nil && held.Fence == fence
	}
}

func (b *browser) materialsForWorker(ctx context.Context, _ *http.Request) (any, error) {
	p, check, err := b.workerCall(ctx, workerMaterialsAction)
	if err != nil {
		return nil, err
	}
	var answer *workerapi.Materials
	err = b.foundation.heldMaterials(ctx, p, check, func(ctx context.Context, tx pgx.Tx, held *workLease) error {
		setOperatorTarget(ctx, held.Request)
		stored, err := readWebsiteMaterials(ctx, tx, held.Request, held.Client)
		if err != nil || stored.revision == "" {
			return err
		}
		photos, err := readWebsitePhotos(ctx, tx, stored.order)
		if err != nil {
			return err
		}
		answer = &workerapi.Materials{
			Business: stored.Business, Services: stored.Services, Contact: stored.Contact, Other: stored.Other,
			Complete: stored.completed, Pictures: []workerapi.MaterialPicture{},
		}
		if stored.hasLogo {
			answer.Pictures = append(answer.Pictures, workerapi.MaterialPicture{Picture: websiteLogoPicture})
		}
		for _, photo := range photos {
			answer.Pictures = append(answer.Pictures, workerapi.MaterialPicture{Picture: photo.ID, Description: photo.Description})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return answer, nil
}

func (b *browser) materialPictureForWorker(ctx context.Context, r *http.Request) (any, error) {
	p, check, err := b.workerCall(ctx, workerPictureAction)
	if err != nil {
		return nil, err
	}
	picture := r.PathValue("picture")
	if picture != websiteLogoPicture && !opaqueRequestID.MatchString(picture) {
		return nil, errOperatorInput
	}
	var answer *workerapi.PictureFile
	err = b.foundation.heldMaterials(ctx, p, check, func(ctx context.Context, tx pgx.Tx, held *workLease) error {
		setOperatorTarget(ctx, held.Request+"/"+picture)
		file, statement, args := workerapi.PictureFile{Type: "image/jpeg"}, websitePhotoFile, []any{held.Request, held.Client, picture}
		if picture == websiteLogoPicture {
			file.Type, statement, args = "image/png", websiteLogoFile, args[:2]
		}
		err := tx.QueryRow(ctx, websiteMaterialsOrder+statement, args...).Scan(&file.Data)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return errTriageStorage
		}
		if err == nil {
			answer = &file
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return answer, nil
}

package identity

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
)

func (s *Foundation) completeWebsiteMaterials(ctx context.Context, p Principal, id string, check workResponseCheck) error {
	tx, client, err := s.beginServiceRequestAsViewer(ctx, p, id, s.websiteMaterialsReady)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	// The confirmation and operator notice commit together. Only the first
	// confirmation for an eligible order creates a notice.
	if _, err := tx.Exec(ctx, websiteMaterialsOrder+`, confirmed AS (
 INSERT INTO portal_website_materials_completions(order_id) SELECT id FROM materials_order
 ON CONFLICT (order_id) DO NOTHING RETURNING order_id
 )
 INSERT INTO portal_operator_mails(kind,request_id,version)
 SELECT 'website-materials',$1,0 FROM confirmed ON CONFLICT DO NOTHING`, id, client); err != nil {
		return errTriageStorage
	}
	return s.finishWebsiteMaterials(ctx, p, tx, id, client, check)
}

func (b *browser) confirmWebsiteMaterials(w http.ResponseWriter, r *http.Request, ctx context.Context, id string, principal Principal, check workResponseCheck) {
	if !singleFormFields(r, "csrf_token", "lang") || len(r.PostForm) != 2 {
		b.writeWebsiteMaterials(w, r, http.StatusBadRequest, "completion", nil, "")
		return
	}
	switch err := b.foundation.completeWebsiteMaterials(ctx, principal, id, check); {
	case err == nil:
		http.Redirect(w, r, b.visible("/portal/requests/"+id+"/materials")+"?lang="+language(r), http.StatusSeeOther)
	case errors.Is(err, pgx.ErrNoRows):
		http.NotFound(w, r)
	case errors.Is(err, errTriageStorage):
		b.writeWebsiteMaterials(w, r, http.StatusServiceUnavailable, "completion", nil, "")
	default:
		b.triageError(w, r, err)
	}
}

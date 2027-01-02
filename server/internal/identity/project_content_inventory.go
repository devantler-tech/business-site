package identity

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

func (s *Foundation) contentInventoryEnabled(ctx context.Context) bool {
	on, err := s.flags.BooleanValue(ctx, "portal-project-content-inventory", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && on
}

func (s *Foundation) operatorContentInventoryReady(ctx context.Context) bool {
	return s.operatorProjectProgressReady(ctx) && s.contentInventoryEnabled(ctx)
}

type projectContentInventory struct {
	Status   string
	Revision int64
}

// readProjectContentInventory is scoped to the authorized project and only
// exposes a choice for projects with a recorded hosting entitlement.
func readProjectContentInventory(ctx context.Context, tx pgx.Tx, id, client string, viewer workMember) (projectContentInventory, error) {
	var content projectContentInventory
	err := tx.QueryRow(ctx, `SELECT status,revision FROM public.portal_operator_project_content_inventory($1,$2,$3,$4,$5::uuid)`,
		id, client, viewer.Issuer, viewer.Subject, viewer.Incarnation).Scan(&content.Status, &content.Revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return projectContentInventory{}, nil
	}
	if err != nil {
		return projectContentInventory{}, errTriageStorage
	}
	return content, nil
}

// customerProjectContent is the latest answer for the customer's own hosted project, or empty
// when the project has no hosting or the setting is off.
func (s *Foundation) customerProjectContent(ctx context.Context, p Principal, client, id string) (string, error) {
	if !s.contentInventoryEnabled(ctx) {
		return "", nil
	}
	var status string
	if err := s.pool.QueryRow(ctx, `SELECT coalesce(public.portal_customer_project_content($1,$2,$3,$4,$5::uuid),'')`,
		id, client, p.issuer, p.subject, p.membershipIncarnation).Scan(&status); err != nil {
		return "", errTriageStorage
	}
	return status, nil
}

func validProjectContent(status string) bool {
	switch status {
	case "undecided", "none", "records":
		return true
	default:
		return false
	}
}

func parseProjectContentInventory(r *http.Request) (projectContentInventory, bool) {
	if err := r.ParseForm(); err != nil {
		return projectContentInventory{}, false
	}
	for name, values := range r.PostForm {
		if len(values) != 1 || name != "csrf_token" && name != "lang" && name != "content" && name != "expected" {
			return projectContentInventory{}, false
		}
	}
	revision, err := strconv.ParseInt(r.PostForm.Get("expected"), 10, 64)
	status := r.PostForm.Get("content")
	return projectContentInventory{Status: status, Revision: revision},
		err == nil && revision >= 0 && validProjectContent(status)
}

func (s *Foundation) recordProjectContentInventory(ctx context.Context, p Principal, id string, input projectContentInventory, check workResponseCheck) error {
	if !s.contentInventoryEnabled(ctx) {
		return ErrDenied
	}
	if input.Revision < 0 || !validProjectContent(input.Status) {
		return errProposalConflict
	}
	review, err := s.beginProjectProgress(ctx, p, id)
	if err != nil {
		return err
	}
	defer review.close()

	current, err := readProjectContentInventory(review.ctx, review.tx, id, review.client, review.viewer)
	if err != nil {
		return err
	}
	if current.Status == "" || current.Revision != input.Revision {
		return errProposalConflict
	}
	if current.Status != input.Status {
		tag, err := review.tx.Exec(review.ctx, `INSERT INTO portal_project_content_inventory
 (request_id,client_id,status,operator_issuer,operator_subject)
 SELECT $1,$2,$3,$4,$5
 WHERE NOT EXISTS (SELECT 1 FROM portal_workspace_settings WHERE workspace_id=$2 AND closed_at IS NOT NULL)`,
			id, review.client, input.Status, p.issuer, p.subject)
		if err != nil {
			return errTriageStorage
		}
		if tag.RowsAffected() != 1 {
			return errProposalConflict
		}
	}
	return s.finishWorkResponse(review.ctx, p, review.tx, s.operatorContentInventoryReady, time.Time{}, review.viewer.Client, check)
}

func (b *browser) submitProjectContentInventory(w http.ResponseWriter, r *http.Request) {
	if !b.foundation.contentInventoryEnabled(r.Context()) {
		http.NotFound(w, r)
		return
	}
	runProjectProgressAction(b, w, r, parseProjectContentInventory, b.foundation.recordProjectContentInventory)
}

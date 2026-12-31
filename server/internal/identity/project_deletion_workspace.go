package identity

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/jackc/pgx/v5"
)

// Offer a review when only expired holds on unaccepted quotes could
// explain the legacy booking block. The project function checks each hold
// again. The original workspace purge still requires no remaining records.
const expiredWorkspaceQuotes = `EXISTS (
 SELECT 1 FROM portal_appointment_reservations r WHERE r.client_id=w.workspace_id)
 AND NOT EXISTS (SELECT 1 FROM portal_appointment_reservations r WHERE r.client_id=w.workspace_id AND (
   r.quote_request_id IS NULL OR NOT EXISTS (
    SELECT 1 FROM portal_request_closures c WHERE c.request_id=r.quote_request_id
    UNION ALL SELECT 1 FROM portal_project_archives a WHERE a.request_id=r.quote_request_id)
   OR NOT EXISTS (SELECT 1 FROM portal_appointment_revisions a WHERE a.reservation_id=r.id)
   OR EXISTS (SELECT 1 FROM portal_appointment_revisions a WHERE a.reservation_id=r.id AND a.held_until>statement_timestamp())))
 AND NOT EXISTS (SELECT 1 FROM portal_proposal_acceptances WHERE client_id=w.workspace_id)
 AND NOT EXISTS (SELECT 1 FROM portal_orders WHERE client_id=w.workspace_id)
 AND NOT EXISTS (SELECT 1 FROM portal_numina_contacts WHERE client_id=w.workspace_id)
 AND NOT EXISTS (SELECT 1 FROM portal_launch_places WHERE client_id=w.workspace_id)`

type workspaceDeletionProject struct {
	ID, Name, Token, Reason                                         string
	Submitted                                                       time.Time
	EligibleOn                                                      *time.Time
	Changes, Messages, Files, Offers, Work, Bookings, Orders, Other int
}

// A workspace closed before individual projects could be archived still
// uses its original name and closure confirmation. The workspace owner
// function independently rejects any order, acceptance or other obligation.
func workspaceRequestsOnly(projects []workspaceDeletionProject) bool {
	for _, item := range projects {
		if item.Reason != "not-closed" {
			return false
		}
	}
	return len(projects) > 0
}

func (b *browser) workspaceDeletionProjects(ctx context.Context, db cleanupQuery, workspace string) ([]workspaceDeletionProject, string, error) {
	actor := humanOperatorAuthority(ctx)
	if actor == nil || actor.principal.viewer != nil {
		return nil, "", ErrDenied
	}
	return b.inspectProjects(ctx, db, actor.principal, nil, workspace)
}

// lockDeletion locks every project of the workspaces involved, in one order and before any row.
// A deletion can hand a workspace's pauses to a project nobody selected, so two deletions in one
// workspace have to wait for each other from the start.
func lockDeletion(ctx context.Context, tx pgx.Tx, ids []string, workspace string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(1869820518,hashtext(id)) FROM (SELECT id FROM portal_requests
 WHERE project_order_id IS NULL AND (client_id=$2 OR client_id IN (SELECT client_id FROM portal_requests WHERE id=ANY($1::text[])))
 ORDER BY id OFFSET 0) projects`, ids, workspace)
	return err
}

// List projects in a fixed order. The form binds all the named projects
// and their dependent rows to a single irreversible decision.
func (b *browser) inspectProjects(ctx context.Context, db cleanupQuery, p Principal, ids []string, workspace string) ([]workspaceDeletionProject, string, error) {
	// The names come out in order, and each project is locked before it is read. Two
	// reviews, or a review and a reopening, then wait for each other instead of failing.
	rows, err := db.Query(ctx, `WITH chosen AS MATERIALIZED (
  SELECT id,pg_advisory_xact_lock(1869820518,hashtext(id)) FROM (SELECT id FROM portal_requests
   WHERE project_order_id IS NULL AND (id=ANY($1::text[]) OR ($5<>'' AND client_id=$5)) ORDER BY id OFFSET 0) o)
 SELECT q.id,`+requestDisplayTitle+`,d.token,d.reason,q.submitted_at,d.eligible_on,coalesce((d.counts->>'changes')::int,0),
 coalesce((d.counts->>'messages')::int,0),coalesce((d.counts->>'files')::int,0),
 coalesce((d.counts->>'offers')::int,0),coalesce((d.counts->>'work')::int,0),coalesce((d.counts->>'bookings')::int,0),
 coalesce((d.counts->>'orders')::int,0),coalesce((d.counts->>'other')::int,0)
 FROM chosen JOIN portal_requests q ON q.id=chosen.id`+requestLatestRevision+requestApplicationDetails+`
 CROSS JOIN LATERAL public.portal_project_delete_state(chosen.id,$2,$3,$4) d
 ORDER BY q.id`, ids, p.issuer, p.subject, p.membershipIncarnation, workspace)
	if err != nil {
		return nil, "", err
	}
	projects, err := pgx.CollectRows(rows, pgx.RowToStructByPos[workspaceDeletionProject])
	if err != nil || len(projects) == 0 {
		return nil, "", err
	}
	hash := sha256.New()
	// A form reviewed with automatic recovery cannot silently switch to manual recovery.
	if b.foundation.customerDeletionJournal == nil {
		_, _ = hash.Write([]byte("manual:"))
	}
	for _, project := range projects {
		binding := project.Token
		if workspace != "" && project.Reason == "not-closed" && !workspaceRequestsOnly(projects) {
			// The workspace's own deletion removes a request that nobody closed or ordered.
			binding = "not-closed:" + project.ID
		}
		if binding == "" {
			return projects, "", nil
		}
		_, _ = hash.Write([]byte(binding))
	}
	return projects, hex.EncodeToString(hash.Sum(nil)), nil
}

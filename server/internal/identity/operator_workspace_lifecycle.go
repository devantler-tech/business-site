package identity

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/jackc/pgx/v5"
)

const workspaceLock = 1869820525
const customerClosureLock = 1869820527

func lockWorkspaceProjects(ctx context.Context, tx pgx.Tx, workspaces ...string) (bool, error) {
	var locked bool
	err := tx.QueryRow(ctx, `SELECT public.portal_lock_workspace_projects($1)`, workspaces).Scan(&locked)
	return locked, err
}

// Take the identity lock, if needed, before this lock. A workspace deletion
// never waits on an identity lock. Both precede invitation and membership writes.
func lockWorkspace(ctx context.Context, tx pgx.Tx, workspace string) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1::int,hashtext($2))`, workspaceLock, workspace); err != nil {
		return fmt.Errorf("lock workspace: %w", err)
	}
	return nil
}

// changeCustomerWorkspace locks the customer before the workspace and checks
// the same operator authority before the change and before committing it.
func (b *browser) changeCustomerWorkspace(ctx context.Context, subject, workspace string, change func(pgx.Tx) (any, error)) (any, error) {
	if humanOperatorAuthority(ctx) == nil {
		return nil, ErrDenied
	}
	setOperatorTarget(ctx, subject)
	tx, err := b.customerIdentityTransaction(ctx, subject)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockWorkspace(ctx, tx, workspace); err != nil {
		return nil, err
	}
	if !b.operatorMutationAllowed(ctx, tx) {
		return nil, ErrDenied
	}
	result, err := change(tx)
	if err != nil {
		return nil, err
	}
	if !b.operatorMutationAllowed(ctx, tx) {
		return nil, ErrDenied
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return result, nil
}

func workspaceOpen(ctx context.Context, query queryRower, workspace string) (bool, error) {
	var open bool
	err := query.QueryRow(ctx, `SELECT NOT EXISTS (
 SELECT 1 FROM portal_workspace_settings WHERE workspace_id=$1 AND closed_at IS NOT NULL)`, workspace).Scan(&open)
	return open, err
}

func workspaceDisplayName(ctx context.Context, query queryRower, workspace string) (string, error) {
	var name string
	err := query.QueryRow(ctx, `SELECT COALESCE(
 (SELECT display_name FROM portal_workspace_settings WHERE workspace_id=$1),$1)`, workspace).Scan(&name)
	return name, err
}

func (b *browser) renameCustomerWorkspace(ctx context.Context, r *http.Request) (any, error) {
	if actor := humanOperatorAuthority(ctx); actor != nil && actor.action == editWorkspaceAction {
		return b.editWorkspace(ctx, r, actor)
	}
	var input struct {
		Workspace string `json:"workspace"`
		Name      string `json:"name"`
	}
	fields := map[string]*string{"workspace": &input.Workspace, "name": &input.Name}
	if err := decodeOperatorInput(r, &input, fields); err != nil || !validCustomerWorkspace(input.Workspace) ||
		!validWorkspaceDisplayName(input.Name) {
		return nil, errOperatorInput
	}
	return b.changeWorkspace(ctx, input.Workspace, func(tx pgx.Tx, _ string, closed bool) (any, error) {
		if closed {
			return nil, errOperatorInput
		}
		_, err := tx.Exec(ctx, `INSERT INTO portal_workspace_settings(workspace_id,display_name) VALUES($1,$2)
 ON CONFLICT(workspace_id) DO UPDATE SET display_name=EXCLUDED.display_name`, input.Workspace, input.Name)
		return map[string]string{"id": input.Workspace, "name": input.Name}, err
	})
}

var errWorkspaceStillBills = errors.New("workspace has active billing")

func (b *browser) deleteCustomerWorkspace(ctx context.Context, r *http.Request) (any, error) {
	var input struct {
		Workspace string `json:"workspace"`
		Confirm   string `json:"confirm"`
	}
	fields := map[string]*string{"workspace": &input.Workspace, "confirm": &input.Confirm}
	if err := decodeOperatorInput(r, &input, fields); err != nil || !validCustomerWorkspace(input.Workspace) || input.Confirm == "" {
		return nil, errOperatorInput
	}
	return b.changeWorkspace(ctx, input.Workspace, func(tx pgx.Tx, name string, closed bool) (any, error) {
		if !sameName(input.Confirm, name) {
			return nil, errOperatorInput
		}
		if !closed {
			if err := b.closeWorkspace(ctx, tx, input.Workspace); err != nil {
				return nil, err
			}
		}
		return map[string]bool{"deleted": true}, nil
	})
}

func (b *browser) changeWorkspace(ctx context.Context, workspace string, change func(pgx.Tx, string, bool) (any, error)) (any, error) {
	tx, err := b.beginWorkspaceChange(ctx, workspace)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Existing invitations and memberships can predate the workspace registry.
	var name string
	var closed, hasOperator bool
	err = tx.QueryRow(ctx, `WITH inventory AS (
 SELECT id FROM portal_workspaces WHERE id=$1
 UNION SELECT client_id FROM portal_memberships WHERE issuer=$2 AND client_id=$1
 UNION SELECT client_id FROM portal_invitations WHERE issuer=$2 AND client_id=$1)
 SELECT COALESCE(w.display_name,i.id),w.closed_at IS NOT NULL,
 EXISTS (SELECT 1 FROM portal_memberships WHERE client_id=i.id AND role='operator')
 FROM inventory i LEFT JOIN portal_workspace_settings w ON w.workspace_id=i.id`, workspace, b.foundation.broker.issuer).Scan(&name, &closed, &hasOperator)
	if errors.Is(err, pgx.ErrNoRows) || hasOperator {
		return nil, errOperatorInput
	}
	if err != nil {
		return nil, err
	}
	if !b.operatorMutationAllowed(ctx, tx) {
		return nil, ErrDenied
	}
	if _, err = tx.Exec(ctx, `INSERT INTO portal_workspaces(id) VALUES($1) ON CONFLICT DO NOTHING`, workspace); err != nil {
		return nil, err
	}
	result, err := change(tx, name, closed)
	if err != nil {
		return nil, err
	}
	if !b.operatorMutationAllowed(ctx, tx) {
		return nil, ErrDenied
	}
	return result, tx.Commit(ctx)
}

func (b *browser) beginWorkspaceChange(ctx context.Context, workspace string) (pgx.Tx, error) {
	actor := humanOperatorAuthority(ctx)
	if actor == nil {
		return nil, ErrDenied
	}
	setOperatorTarget(ctx, workspace)
	tx, err := b.foundation.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	if actor.action == "workspaces.purge" {
		var current bool
		current, err = lockWorkspaceProjects(ctx, tx, workspace)
		if err == nil && !current {
			err = errOperatorInput
		}
	} else {
		err = lockWorkspace(ctx, tx, workspace)
	}
	if err != nil {
		_ = tx.Rollback(ctx)
		return nil, err
	}
	return tx, nil
}

func (b *browser) closeWorkspace(ctx context.Context, tx pgx.Tx, workspace string) error {
	// Before the members go: only a member can collect the code.
	if owed, err := b.foundation.codeStillOwed(ctx, tx, workspace); err != nil {
		return err
	} else if owed {
		return errWorkspaceOwesCode
	}
	issuer := b.foundation.broker.issuer
	if _, err := tx.Exec(ctx, `UPDATE portal_invitations SET revoked=true
 WHERE issuer=$1 AND client_id=$2 AND role='client' AND NOT revoked`, issuer, workspace); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `DELETE FROM portal_memberships
 WHERE issuer=$1 AND client_id=$2 AND role='client' RETURNING subject,incarnation::text`, issuer, workspace)
	if err != nil {
		return err
	}
	type removedMember struct{ Subject, Incarnation string }
	removed, err := pgx.CollectRows(rows, pgx.RowToStructByPos[removedMember])
	if err != nil {
		return err
	}
	var billing bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM portal_orders o WHERE o.client_id=$1 AND (`+activeWorkspaceBilling+`))
 OR EXISTS (SELECT 1 FROM portal_suggestion_events e WHERE e.client_id=$1
  AND e.state IN ('build','ready','accepted') AND NOT EXISTS (
   SELECT 1 FROM portal_suggestion_events done WHERE done.feature=e.feature AND done.seq>e.seq))
 OR EXISTS (SELECT 1 FROM portal_workspace_archives a JOIN portal_requests r ON r.client_id=a.workspace_id
  WHERE a.workspace_id=$1 AND r.project_order_id IS NULL AND public.portal_project_close_reason(r.id) IS DISTINCT FROM '')`, workspace).Scan(&billing); err != nil {
		return err
	}
	if billing {
		return errWorkspaceStillBills
	}
	if _, err := tx.Exec(ctx, `INSERT INTO portal_workspace_settings(workspace_id,closed_at) VALUES($1,now())
 ON CONFLICT(workspace_id) DO UPDATE SET closed_at=EXCLUDED.closed_at`, workspace); err != nil {
		return err
	}
	closedAccounts := make([]string, 0, len(removed))
	for _, member := range removed {
		if customeridentity.DexUser(member.Subject, customeridentity.ZitadelConnectorID) != "" && b.foundation.canInvite(member.Subject, "client") {
			closedAccounts = append(closedAccounts, member.Incarnation)
		}
	}
	return recordClosedCustomerAccounts(ctx, tx, issuer, workspace, closedAccounts)
}

func recordClosedCustomerAccounts(ctx context.Context, tx pgx.Tx, issuer, workspace string, closedAccounts []string) error {
	if len(closedAccounts) == 0 {
		return nil
	}
	// Two different workspaces can close for the same customer. Serialize the
	// final-access check after the membership writes, then read it in a fresh
	// statement. These locks never precede an identity or workspace lock.
	rows, err := tx.Query(ctx, `SELECT DISTINCT hashtext(h.issuer || ' ' || h.subject) AS lock_key
 FROM portal_membership_transitions h
 WHERE h.issuer=$1 AND h.client_id=$2 AND h.role='client' AND h.kind='delete'
 AND h.previous_incarnation=ANY($3::uuid[]) ORDER BY lock_key`, issuer, workspace, closedAccounts)
	if err != nil {
		return err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[int32])
	if err != nil {
		return err
	}
	for _, key := range keys {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1::int,$2::int)`, customerClosureLock, key); err != nil {
			return err
		}
	}
	// An invitation does not extend an existing membership. Keep its last
	// access date so the directory can show the deadline once the invite ends.
	var recorded bool
	err = tx.QueryRow(ctx, `WITH removed AS (
 SELECT h.incarnation,h.recorded_at,h.subject FROM portal_membership_transitions h
 JOIN unnest($3::text[]) AS prior(incarnation) ON h.previous_incarnation=prior.incarnation::uuid
 WHERE h.issuer=$1 AND h.client_id=$2 AND h.role='client' AND h.kind='delete'
), eligible AS (
 SELECT h.incarnation,h.recorded_at FROM removed h
 WHERE NOT EXISTS (SELECT 1 FROM portal_memberships m WHERE m.issuer=$1 AND m.subject=h.subject AND NOT m.revoked)
), recorded AS (
 INSERT INTO portal_customer_account_closures(membership_event,closed_at,remove_by)
 SELECT incarnation,recorded_at,recorded_at+interval '720 hours' FROM eligible
 RETURNING membership_event
)
 SELECT (SELECT count(*) FROM removed)=cardinality($3::text[])
    AND (SELECT count(*) FROM eligible)=(SELECT count(*) FROM recorded)`, issuer, workspace, closedAccounts).Scan(&recorded)
	if err != nil || !recorded {
		return errTriageStorage
	}
	return nil
}

func (b *browser) removeCustomerMember(ctx context.Context, r *http.Request) (any, error) {
	input, err := managementFields(r, "workspace", "subject")
	if err != nil || !validCustomerWorkspace(input.Workspace) || input.Subject == "" || len(input.Subject) > 512 ||
		strings.ContainsFunc(input.Subject, unicode.IsControl) || !b.foundation.canInvite(input.Subject, "client") {
		return nil, errOperatorInput
	}
	return b.changeCustomerWorkspace(ctx, input.Subject, input.Workspace, func(tx pgx.Tx) (any, error) {
		issuer := b.foundation.broker.issuer
		var incarnation string
		var revoked bool
		err := tx.QueryRow(ctx, `DELETE FROM portal_memberships
 WHERE issuer=$1 AND subject=$2 AND client_id=$3 AND role='client' RETURNING incarnation::text,revoked`,
			issuer, input.Subject, input.Workspace).Scan(&incarnation, &revoked)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errOperatorInput
		}
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `UPDATE portal_invitations SET revoked=true
 WHERE issuer=$1 AND subject=$2 AND client_id=$3 AND role='client' AND NOT revoked`,
			issuer, input.Subject, input.Workspace); err != nil {
			return nil, err
		}
		if user := customeridentity.DexUser(input.Subject, customeridentity.ZitadelConnectorID); user != "" {
			if revoked {
				if err := b.restoreSignInForRemovedLegacyMember(ctx, tx, issuer, input.Subject, incarnation, user); err != nil {
					return nil, err
				}
			}
			if err := recordClosedCustomerAccounts(ctx, tx, issuer, input.Workspace, []string{incarnation}); err != nil {
				return nil, err
			}
		}
		return map[string]bool{"removed": true}, nil
	})
}

// Undo only blocks recorded by the former portal deactivation action after the
// membership's current revocation. Provider security controls stay independent.
func (b *browser) restoreSignInForRemovedLegacyMember(ctx context.Context, tx pgx.Tx, issuer, subject, incarnation, user string) error {
	var portalBlocked bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (
 SELECT 1 FROM portal_membership_transitions h JOIN portal_operator_audit a
   ON a.target=$4 AND a.actor_issuer=h.issuer AND a.at>=h.recorded_at
 WHERE h.incarnation::text=$3 AND h.issuer=$1 AND h.subject=$2 AND h.revoked
   AND a.action='members.deactivate' AND a.outcome='allowed')`, issuer, subject, incarnation, operatorAuditTarget(subject)).Scan(&portalBlocked)
	if err != nil || !portalBlocked {
		return err
	}
	if b.foundation.customers == nil {
		return errTriageStorage
	}
	return b.foundation.customers.ReactivateUser(ctx, user, func() bool { return b.operatorMutationAllowed(ctx, tx) })
}

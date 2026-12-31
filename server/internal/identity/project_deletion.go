package identity

import (
	"context"
	_ "embed"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed project-deletion.sql
var projectDeletionSchema string

const deletionCalls = "public.portal_project_delete_preview(text,text,text,uuid),public.portal_project_delete_state(text,text,text,uuid),public.portal_delete_project(text,text,text,uuid,text)"

var deletionInternals = []string{
	"public.portal_project_inventory()",
	"public.portal_project_snapshot(text)",
	"public.portal_project_review_date(text,text[],text[])",
	"public.portal_project_delete_service(text[],text,text,uuid)",
}

// ProjectRemoval binds the identity of a deleted request to its original
// workspace and operator. It contains no customer text, title or project data.
type ProjectRemoval struct {
	Request, Workspace           string
	CreatedAt                    time.Time
	Issuer, Subject, Incarnation string
}

type projectDeletionJournal interface {
	RecordProjectIntent(context.Context, ProjectRemoval) error
	RecordProjectConfirmation(context.Context, ProjectRemoval) error
}

func (b *browser) deleteProjects(ctx context.Context, tx pgx.Tx, expected map[string]string) error {
	records, err := b.prepareProjectDeletion(ctx, tx, expected)
	if err != nil {
		return err
	}
	return b.commitProjectDeletion(ctx, tx, records)
}

func (b *browser) prepareProjectDeletion(ctx context.Context, tx pgx.Tx, expected map[string]string) ([]ProjectRemoval, error) {
	actor := humanOperatorAuthority(ctx)
	if actor == nil || actor.principal.viewer != nil || len(expected) == 0 {
		return nil, ErrDenied
	}
	p := actor.principal
	records := make([]ProjectRemoval, 0, len(expected))
	// Stable lock order across overlapping selections. Defer journal writes
	// until every selected project has passed its locked recheck.
	ids := slices.Sorted(maps.Keys(expected))
	for _, id := range ids {
		if token, err := deletionToken(ctx, tx, p, id); err != nil || token == "" || token != expected[id] {
			return nil, errors.Join(err, errOperatorInput)
		}
	}
	for _, id := range ids {
		if !b.operatorMutationAllowed(ctx, tx) {
			return nil, ErrDenied
		}
		record := ProjectRemoval{Request: id, Issuer: p.issuer, Subject: p.subject, Incarnation: p.membershipIncarnation}
		if err := tx.QueryRow(ctx, `SELECT client_id,submitted_at FROM public.portal_requests
    WHERE id=$1 AND project_order_id IS NULL`, id).Scan(&record.Workspace, &record.CreatedAt); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, errOperatorInput
			}
			return nil, err
		}
		record.CreatedAt = record.CreatedAt.UTC()
		// Every row was read and locked above, so only this transaction can have changed one since:
		// deleting a project moves its workspace's pauses to the next project.
		token, err := deletionToken(ctx, tx, p, id)
		if err != nil {
			return nil, err
		}
		if err := record.delete(ctx, tx, token); err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, nil
}

// deletionToken names the rows of a project that can be deleted now, and locks them.
func deletionToken(ctx context.Context, tx pgx.Tx, p Principal, id string) (token string, err error) {
	err = tx.QueryRow(ctx, `SELECT token FROM public.portal_project_delete_state($1,$2,$3,$4::uuid)`,
		id, p.issuer, p.subject, p.membershipIncarnation).Scan(&token)
	return token, err
}

func (r ProjectRemoval) delete(ctx context.Context, tx pgx.Tx, token string) error {
	var result string
	if err := tx.QueryRow(ctx, `SELECT public.portal_delete_project($1,$2,$3,$4::uuid,$5)`,
		r.Request, r.Issuer, r.Subject, r.Incarnation, token).Scan(&result); err != nil {
		return err
	}
	if result != "deleted" {
		return errOperatorInput
	}
	return nil
}

// commitProjectDeletion ends the transaction. The setting behind the page can be switched off
// while a lock or the recovery log is slow, so recheck it last.
func (b *browser) commitProjectDeletion(ctx context.Context, tx pgx.Tx, records []ProjectRemoval) error {
	journal, ok := b.foundation.customerDeletionJournal.(projectDeletionJournal)
	if len(records) == 0 || !ok && b.foundation.customerDeletionJournal != nil {
		// A connected log that cannot record projects must never be bypassed.
		return ErrDenied
	}
	if journal != nil {
		for _, record := range records {
			if !b.operatorMutationAllowed(ctx, tx) {
				return ErrDenied
			}
			if err := journal.RecordProjectIntent(ctx, record); err != nil {
				return err
			}
		}
	}
	if !b.foundation.triageReady(ctx) || !b.operatorMutationAllowed(ctx, tx) {
		return ErrDenied
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if journal == nil {
		// Only the database's opaque ID survives in the server log. This is
		// a manual restore aid, never evidence for automatic replay.
		for _, record := range records {
			slog.Info("project_deleted", "request_id", record.Request)
		}
		return nil
	}
	// A missing confirmation leaves recovery on hold. Never confirm a
	// transaction that might have rolled back.
	for _, record := range records {
		if err := journal.RecordProjectConfirmation(ctx, record); err != nil {
			return err
		}
	}
	return nil
}

// ReplayProjectRemoval runs under the same offline restore hold as account
// replay. An earlier backup can predate closing. Repeat the normal guarded
// close in that case, never bypassing an order, active work or changed owner.
func ReplayProjectRemoval(ctx context.Context, pool *pgxpool.Pool, issuer string, operators []string, r ProjectRemoval, held func() bool) error {
	if pool == nil || issuer == "" || issuer != r.Issuer || !slices.Contains(operators, r.Subject) || held == nil || !held() {
		return ErrDenied
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockDeletion(ctx, tx, []string{r.Request}, ""); err != nil {
		return err
	}
	var workspace string
	var submitted time.Time
	err = tx.QueryRow(ctx, `SELECT client_id,submitted_at FROM public.portal_requests WHERE id=$1`, r.Request).Scan(&workspace, &submitted)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil || workspace != r.Workspace || !submitted.Equal(r.CreatedAt) || !held() {
		return ErrDenied
	}
	state := func() (string, string, error) {
		var reason, token string
		err := tx.QueryRow(ctx, `SELECT reason,token FROM public.portal_project_delete_state($1,$2,$3,$4::uuid)`,
			r.Request, r.Issuer, r.Subject, r.Incarnation).Scan(&reason, &token)
		return reason, token, err
	}
	reason, token, err := state()
	if err == nil && reason == "not-closed" && held() {
		var outcome string
		err = tx.QueryRow(ctx, `SELECT public.portal_archive_project($1,$2,$3,$4::uuid,false)`, r.Request, r.Issuer, r.Subject, r.Incarnation).Scan(&outcome)
		if err != nil || outcome != "closed" {
			return ErrDenied
		}
		reason, token, err = state()
	}
	if err != nil || reason != "eligible" || !held() {
		return ErrDenied
	}
	if err = r.delete(ctx, tx, token); err != nil {
		return err
	}
	if !held() {
		return ErrDenied
	}
	return tx.Commit(ctx)
}

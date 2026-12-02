package identity

import (
	"context"
	"errors"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/jackc/pgx/v5"
)

// ReplayCustomerRemoval applies one authenticated confirmation while both
// restored services are held offline. The caller verifies the journal first.
func (s *Foundation) ReplayCustomerRemoval(ctx context.Context, issuer string, target CustomerDeletionTarget,
	provider CustomerAccountDeletion, restoreHeld func() bool) error {
	if s == nil || s.pool == nil || s.broker == nil || issuer == "" || s.broker.issuer != issuer || provider == nil ||
		restoreHeld == nil || !restoreHeld() || !validCustomerDeletionTarget(target, target.UserID) {
		return ErrDenied
	}
	subject := customeridentity.DexSubject(target.UserID, customeridentity.ZitadelConnectorID)
	if !s.isCustomerSignIn(subject) || customerAccountID(subject) != target.UserID {
		return ErrDenied
	}
	tx, err := s.beginCustomerIdentityTransaction(ctx, subject)
	if err != nil {
		return err
	}
	// If confirmation or commit fails, resume with the same provider identity.
	defer func() { _ = tx.Rollback(ctx) }()
	if !restoreHeld() {
		return ErrDenied
	}
	var operator bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (
 SELECT 1 FROM portal_memberships WHERE issuer=$1 AND subject=$2 AND role='operator')`,
		issuer, subject).Scan(&operator); err != nil {
		return err
	}
	if operator {
		return ErrDenied
	}
	if err := prepareRestoredCustomerRemoval(ctx, tx, issuer, subject, target); err != nil {
		return err
	}
	if !restoreHeld() {
		return ErrDenied
	}
	if err := provider.DeleteCustomerAccount(ctx, target, restoreHeld); err != nil {
		return err
	}
	if !restoreHeld() {
		return ErrDenied
	}
	if _, err := tx.Exec(ctx, `UPDATE portal_customer_deletions SET confirmed_at=clock_timestamp()
 WHERE issuer=$1 AND subject=$2 AND confirmed_at IS NULL`, issuer, subject); err != nil {
		return err
	}
	if !restoreHeld() {
		return ErrDenied
	}
	return tx.Commit(ctx)
}

func prepareRestoredCustomerRemoval(ctx context.Context, tx pgx.Tx, issuer, subject string, target CustomerDeletionTarget) error {
	var organization, created string
	err := tx.QueryRow(ctx, `SELECT provider_organization,provider_created_at FROM portal_customer_deletions
 WHERE issuer=$1 AND subject=$2`, issuer, subject).Scan(&organization, &created)
	if errors.Is(err, pgx.ErrNoRows) {
		return stageCustomerAccountAccessRemoval(ctx, tx, issuer, subject, target)
	}
	if err != nil {
		return err
	}
	if organization != target.Organization || created != target.CreatedAt.UTC().Format(time.RFC3339Nano) {
		return ErrDenied
	}
	return revokeCustomerAccountAccess(ctx, tx, issuer, subject)
}

package identity

import (
	"context"
	"errors"
	"net/url"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// NewRestoredCustomerRemoval binds the restored database and its original issuer.
// The replay job must keep sign-in closed, so it only needs the issuer as a
// database key. The returned function cannot serve or discover sign-in.
func NewRestoredCustomerRemoval(pool *pgxpool.Pool, issuer string, operators []string,
	provider CustomerAccountDeletion, restoreHeld func() bool,
) (func(context.Context, string, CustomerDeletionTarget) error, error) {
	u, err := url.Parse(issuer)
	if pool == nil || provider == nil || restoreHeld == nil || err != nil || u.Scheme != "https" ||
		u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.String() != issuer {
		return nil, ErrDenied
	}
	recovery := New(pool, &Broker{issuer: issuer}, nil)
	if err := recovery.LinkOperators(operators); err != nil {
		return nil, err
	}
	return func(ctx context.Context, observedIssuer string, target CustomerDeletionTarget) error {
		return recovery.ReplayCustomerRemoval(ctx, observedIssuer, target, provider, restoreHeld)
	}, nil
}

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
	if err := provider.DeleteCustomerAccount(ctx, target, "", restoreHeld); err != nil {
		return err
	}
	if !restoreHeld() {
		return ErrDenied
	}
	if err := recordCustomerRemovalConfirmation(ctx, tx, issuer, subject); err != nil {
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

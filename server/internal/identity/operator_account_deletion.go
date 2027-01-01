package identity

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/jackc/pgx/v5"
)

// CustomerDeletionTarget identifies the original provider account.
type CustomerDeletionTarget = customeridentity.DeletionTarget

// CustomerAccountDeletionJournal preserves both stages across restoration of
// the portal and sign-in databases. Each write is durable and idempotent for
// the exact target. Recovery may replay a confirmed entry. An intent without
// confirmation requires resolution before the affected restored account can sign in.
type CustomerAccountDeletionJournal interface {
	RecordDeletionIntent(ctx context.Context, issuer string, target CustomerDeletionTarget) error
	RecordDeletionConfirmation(ctx context.Context, issuer string, target CustomerDeletionTarget) error
}

// CustomerAccountDeletion is the separate authority for permanently removing a
// customer identity. A directory credential alone cannot authorize deletion.
type CustomerAccountDeletion interface {
	AuthorizeDeletion(ctx context.Context, userID string) (CustomerDeletionTarget, error)
	// DeleteCustomerAccount returns nil only once the original identity is absent.
	// Check the exact organization and creation time under the provider-side
	// eligibility guard and call allowed before any irreversible operation.
	// When warned is supplied, a still-present account must have that verified address.
	DeleteCustomerAccount(ctx context.Context, target CustomerDeletionTarget, warned string, allowed func() bool) error
}

// LinkCustomerAccountDeletion installs an independently guarded deletion capability.
// It must run before serving requests and leaves browser authorization unchanged.
func (s *Foundation) LinkCustomerAccountDeletion(deletion CustomerAccountDeletion, journal CustomerAccountDeletionJournal) error {
	if s == nil || deletion == nil || journal == nil || s.customers == nil {
		return ErrDenied
	}
	s.customerDeletion = deletion
	s.customerDeletionJournal = journal
	return nil
}

const customerDeletionExists = `EXISTS (
 SELECT 1 FROM portal_customer_deletions WHERE issuer=$1 AND subject=$2)`

func (b *browser) deleteCustomerAccount(ctx context.Context, r *http.Request) (any, error) {
	executor := b.foundation.customerDeletion
	if humanOperatorAuthority(ctx) == nil || executor == nil {
		return nil, ErrDenied
	}
	var input struct {
		Subject string `json:"subject"`
		Confirm string `json:"confirm"`
	}
	if err := decodeOperatorInput(r, &input, map[string]*string{"subject": &input.Subject, "confirm": &input.Confirm}); err != nil {
		return nil, err
	}
	id := customerAccountID(input.Subject)
	if id == "" || (input.Confirm != "DELETE" && input.Confirm != "RETRY") || !b.foundation.isCustomerSignIn(input.Subject) || input.Subject == previewSubject {
		return nil, errOperatorInput
	}
	setOperatorTarget(ctx, input.Subject)
	issuer := b.foundation.broker.issuer
	if input.Confirm == "DELETE" {
		if err := b.stageCustomerAccountDeletion(ctx, issuer, input.Subject, id); err != nil {
			return nil, err
		}
	}
	if err := b.confirmCustomerAccountDeletion(ctx, issuer, input.Subject, id); err != nil {
		return nil, err
	}
	return map[string]bool{"deleted": true}, nil
}

func (b *browser) stageCustomerAccountDeletion(ctx context.Context, issuer, subject, id string) error {
	tx, err := b.customerIdentityTransaction(ctx, subject)
	if err != nil {
		return err
	}
	// Rollback closes the connection after a refusal or a failed attempt.
	defer func() { _ = tx.Rollback(ctx) }()
	var previouslyRequested, operator, waiting bool
	err = tx.QueryRow(ctx, `SELECT `+customerDeletionExists+`,
 EXISTS (SELECT 1 FROM portal_memberships WHERE issuer=$1 AND subject=$2 AND role='operator'),
 EXISTS (SELECT 1 FROM portal_account_expiry_warnings w JOIN portal_membership_transitions t ON t.incarnation=w.membership_event
 WHERE t.issuer=$1 AND t.subject=$2 AND w.state='sent' AND w.delete_on>(now() AT TIME ZONE 'Europe/Copenhagen')::date)`,
		issuer, subject).Scan(&previouslyRequested, &operator, &waiting)
	if err != nil {
		return err
	}
	if operator || waiting || !b.operatorMutationAllowed(ctx, tx) {
		return ErrDenied
	}
	if previouslyRequested {
		return nil
	}
	account, err := b.foundation.customers.Account(ctx, id)
	if err != nil {
		return err
	}
	if account.ID != id {
		return ErrDenied
	}
	target, err := b.foundation.customerDeletion.AuthorizeDeletion(ctx, id)
	if err != nil {
		return err
	}
	if !validCustomerDeletionTarget(target, id) || !b.operatorMutationAllowed(ctx, tx) {
		return ErrDenied
	}
	if err := stageCustomerAccountAccessRemoval(ctx, tx, issuer, subject, target); err != nil {
		return err
	}
	if !b.operatorMutationAllowed(ctx, tx) {
		return ErrDenied
	}
	return tx.Commit(ctx)
}

func validCustomerDeletionTarget(target CustomerDeletionTarget, id string) bool {
	return id != "" && target.UserID == id && target.Organization != "" && len(target.Organization) <= 200 &&
		!strings.ContainsFunc(target.Organization, unicode.IsSpace) && !strings.ContainsFunc(target.Organization, unicode.IsControl) &&
		!target.CreatedAt.IsZero() && !target.CreatedAt.After(time.Now())
}

func stageCustomerAccountAccessRemoval(ctx context.Context, tx pgx.Tx, issuer, subject string, target CustomerDeletionTarget) error {
	if err := recordCustomerDeletionRequest(ctx, tx, issuer, subject, target); err != nil {
		return err
	}
	return revokeCustomerAccountAccess(ctx, tx, issuer, subject)
}

func recordCustomerDeletionRequest(ctx context.Context, tx pgx.Tx, issuer, subject string, target CustomerDeletionTarget) error {
	_, err := tx.Exec(ctx, `INSERT INTO portal_customer_deletions(issuer,subject,provider_organization,provider_created_at) VALUES ($1,$2,$3,$4)`,
		issuer, subject, target.Organization, target.CreatedAt.UTC().Format(time.RFC3339Nano))
	return err
}

func revokeCustomerAccountAccess(ctx context.Context, tx pgx.Tx, issuer, subject string) error {
	if _, err := tx.Exec(ctx, `DELETE FROM portal_memberships WHERE issuer=$1 AND subject=$2 AND role='client'`, issuer, subject); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE portal_invitations SET revoked=true WHERE issuer=$1 AND subject=$2 AND role='client' AND NOT revoked`, issuer, subject)
	return err
}

func (b *browser) confirmCustomerAccountDeletion(ctx context.Context, issuer, subject, id string) error {
	tx, err := b.customerIdentityTransaction(ctx, subject)
	if err != nil {
		return err
	}
	// A retry takes the same lock and returns the recorded confirmation.
	defer func() { _ = tx.Rollback(ctx) }()
	return b.foundation.finishCustomerDeletion(ctx, tx, issuer, subject, id, "", func() bool {
		return b.operatorMutationAllowed(ctx, tx)
	})
}

// Both operator and expiry requests use the original recorded target, journal
// and absence check. Each caller retains its own authority under the identity lock.
func (s *Foundation) finishCustomerDeletion(ctx context.Context, tx pgx.Tx, issuer, subject, id, warned string, allowed func() bool) error {
	var confirmed, operator, automatic bool
	target := CustomerDeletionTarget{UserID: id}
	var createdAt string
	err := tx.QueryRow(ctx, `SELECT confirmed_at IS NOT NULL,provider_organization,provider_created_at,
 EXISTS (SELECT 1 FROM portal_memberships WHERE issuer=$1 AND subject=$2 AND role='operator'),
 EXISTS (SELECT 1 FROM portal_account_expiry_receipts WHERE issuer=$1 AND subject=$2)
 FROM portal_customer_deletions WHERE issuer=$1 AND subject=$2`, issuer, subject).
		Scan(&confirmed, &target.Organization, &createdAt, &operator, &automatic)
	if errors.Is(err, pgx.ErrNoRows) {
		return errOperatorInput
	}
	if err != nil || confirmed {
		return err
	}
	if operator || automatic != (warned != "") || !allowed() {
		return ErrDenied
	}
	target.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt)
	if err != nil || target.CreatedAt.IsZero() {
		return errTriageStorage
	}
	if err := s.customerDeletionJournal.RecordDeletionIntent(ctx, issuer, target); err != nil {
		return err
	}
	if !allowed() {
		return ErrDenied
	}
	if err := s.customerDeletion.DeleteCustomerAccount(ctx, target, warned, allowed); err != nil {
		return err
	}
	if err := s.customerDeletionJournal.RecordDeletionConfirmation(ctx, issuer, target); err != nil {
		return err
	}
	if err := recordCustomerRemovalConfirmation(ctx, tx, issuer, subject); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func recordCustomerRemovalConfirmation(ctx context.Context, tx pgx.Tx, issuer, subject string) error {
	_, err := tx.Exec(ctx, `UPDATE portal_customer_deletions SET confirmed_at=clock_timestamp()
 WHERE issuer=$1 AND subject=$2 AND confirmed_at IS NULL`, issuer, subject)
	return err
}

package identity

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/jackc/pgx/v5"
)

const signUpAccountLock = 1869820537

// errSignUpKnown means that the account already belongs to a workspace, or did once.
var errSignUpKnown = errors.New("the account already has access")

// openSignUp gives the owner of a confirmed address one account and one empty workspace,
// and returns the page where they choose a password. It returns "" for somebody who can
// only sign in. Every step finds what an earlier attempt finished, so a retry does the rest.
func (s *Foundation) openSignUp(ctx context.Context, form signUpForm) (string, error) {
	// One at a time for each address, also across processes.
	connection, release, err := holdSessionLock(ctx, s.pool, signUpAccountLock, strings.ToLower(deliveryEmail(form.Email)))
	if err != nil {
		return "", err
	}
	defer release()
	allowed := func() bool { return s.signUpReady(ctx) }
	id, open, err := s.customers.SignUpUser(ctx, form.FirstName, form.LastName, form.Email, form.Lang, allowed)
	if err != nil || !open {
		return "", err
	}
	subject := customeridentity.DexSubject(id, customeridentity.ZitadelConnectorID)
	err = s.openSignUpWorkspace(ctx, connection.Begin, subject, "ws-"+strings.ToLower(secret()), form.FirstName+" "+form.LastName)
	if err != nil && !errors.Is(err, errSignUpKnown) {
		return "", err
	}
	return s.customers.PasswordPage(ctx, id, form.Email, allowed)
}

// openSignUpWorkspace makes a new workspace and invites the account to it. The first
// sign-in accepts the invitation, like for every other customer.
func (s *Foundation) openSignUpWorkspace(ctx context.Context, begin func(context.Context) (pgx.Tx, error), subject, workspace, name string) error {
	if !validCustomerWorkspace(workspace) {
		return ErrDenied
	}
	if letters := []rune(name); len(letters) > 100 {
		name = strings.TrimSpace(string(letters[:100]))
	}
	invitation := Invitation{s.broker.issuer, subject, workspace, "client", time.Now().Add(7 * 24 * time.Hour)}
	return s.invite(ctx, invitation, false, begin, func(tx pgx.Tx, token []byte) error {
		var known bool
		// The history also holds access that was removed again.
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM portal_membership_transitions WHERE issuer=$1 AND subject=$2)
 OR EXISTS (SELECT 1 FROM portal_invitations WHERE issuer=$1 AND subject=$2 AND token_digest<>$3)`,
			invitation.Issuer, subject, token).Scan(&known); err != nil {
			return err
		}
		if known {
			return errSignUpKnown
		}
		tag, err := tx.Exec(ctx, `INSERT INTO portal_workspaces(id) SELECT $1
 WHERE NOT EXISTS (SELECT 1 FROM portal_memberships WHERE client_id=$1)
 AND NOT EXISTS (SELECT 1 FROM portal_invitations WHERE client_id=$1 AND token_digest<>$2)
 ON CONFLICT DO NOTHING`, workspace, token)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrDenied // Somebody else has this workspace.
		}
		if _, err = tx.Exec(ctx, `INSERT INTO portal_workspace_settings(workspace_id,display_name,signed_up_at)
 VALUES($1,$2,clock_timestamp())`, workspace, name); err != nil {
			return err
		}
		if !s.signUpReady(ctx) {
			return ErrDenied
		}
		return nil
	})
}

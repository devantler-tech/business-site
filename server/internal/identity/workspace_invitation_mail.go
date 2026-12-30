package identity

import (
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
)

type workspaceInvitationNotice struct {
	recipient, lang, signIn string
	nativeSetup             bool
}

func (notice workspaceInvitationNotice) queue(ctx context.Context, tx pgx.Tx, token []byte) error {
	var to, signIn any
	if !notice.nativeSetup {
		to, signIn = notice.recipient, notice.signIn
	}
	_, err := tx.Exec(ctx, `INSERT INTO portal_workspace_invitation_notices(invitation_digest,native_setup,recipient,language,sign_in_url)
 VALUES($1,$2,$3,$4,$5) ON CONFLICT(invitation_digest) DO NOTHING`, token, notice.nativeSetup, to, notice.lang, signIn)
	return err
}

const pendingWorkspaceInvitationMail = `FROM portal_workspace_invitation_notices n
 JOIN portal_invitations i ON i.token_digest=n.invitation_digest
 WHERE NOT n.native_setup AND i.role='client' AND NOT i.revoked AND i.expires_at>clock_timestamp()
 AND NOT EXISTS (SELECT 1 FROM portal_workspace_settings w WHERE w.workspace_id=i.client_id AND w.closed_at IS NOT NULL)
 AND NOT EXISTS (SELECT 1 FROM portal_workspace_invitation_deliveries d WHERE d.invitation_digest=n.invitation_digest)`

const retryableWorkspaceInvitationMail = pendingWorkspaceInvitationMail + `
 AND NOT n.submission_unconfirmed AND n.attempt_count<3 + n.operator_retry::int`

func (s *Foundation) sendWorkspaceInvitationNotices(ctx context.Context, conn *pgx.Conn, m Mailer) error {
	rows, err := conn.Query(ctx, `SELECT i.token_digest `+retryableWorkspaceInvitationMail+`
 ORDER BY n.last_attempt_at NULLS FIRST,i.expires_at,i.token_digest LIMIT 20`)
	if err != nil {
		return errTriageStorage
	}
	tokens, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		return errTriageStorage
	}
	var failures error
	for _, token := range tokens {
		if !s.ready(ctx) {
			break
		}
		failures = errors.Join(failures, sendWorkspaceInvitationNotice(ctx, conn, m, token))
	}
	return failures
}

func sendWorkspaceInvitationNotice(ctx context.Context, conn *pgx.Conn, m Mailer, token []byte) error {
	delivery, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	// Commit the attempt first, so losing the SMTP reply or the delivery
	// transaction leaves this invitation held.
	claim, err := conn.Exec(delivery, `WITH candidate AS (
 SELECT i.token_digest `+retryableWorkspaceInvitationMail+` AND i.token_digest=$1 FOR UPDATE OF i
 ) UPDATE portal_workspace_invitation_notices n
 SET last_attempt_at=clock_timestamp(), attempt_count=n.attempt_count+1, submission_unconfirmed=true
 FROM candidate WHERE n.invitation_digest=candidate.token_digest`, token)
	if err != nil {
		return errTriageStorage
	}
	if claim.RowsAffected() == 0 {
		return nil
	}

	// A redemption or revocation must finish before this check or wait for the
	// bounded delivery attempt. No mail is sent for an already invalid invite.
	tx, err := conn.Begin(delivery)
	if err != nil {
		return errTriageStorage
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var notice workspaceInvitationNotice
	var workspaceName string
	err = tx.QueryRow(delivery, `SELECT n.recipient,n.language,n.sign_in_url,
 COALESCE((SELECT display_name FROM portal_workspace_settings WHERE workspace_id=i.client_id),'') `+pendingWorkspaceInvitationMail+`
 AND i.token_digest=$1 AND n.submission_unconfirmed FOR UPDATE OF i`, token).Scan(&notice.recipient, &notice.lang, &notice.signIn, &workspaceName)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return errTriageStorage
	}
	sendErr := m.Send(delivery, notice.message(token, workspaceName))
	if errors.Is(sendErr, mail.ErrDeliveryUnconfirmed) {
		return sendErr
	}
	// The outcome is saved even when the attempt used up its time or the portal is stopping.
	outcome, finish := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer finish()
	if sendErr == nil {
		if _, err := tx.Exec(outcome, `INSERT INTO portal_workspace_invitation_deliveries(invitation_digest) VALUES($1)`, token); err != nil {
			return errTriageStorage
		}
	}
	if _, err := tx.Exec(outcome, `UPDATE portal_workspace_invitation_notices SET submission_unconfirmed=false
 WHERE invitation_digest=$1`, token); err != nil {
		return errTriageStorage
	}
	if err := tx.Commit(outcome); err != nil {
		return errTriageStorage
	}
	return sendErr
}

func (notice workspaceInvitationNotice) message(token []byte, workspaceName string) mail.Message {
	subject := "Your Devantler Tech workspace invitation"
	intro := "You’ve been invited to a workspace in the Devantler Tech client portal."
	label := "Workspace"
	action := "Use your existing account. If you already have a workspace, go to Workspaces and choose Accept invitation."
	if notice.lang == "da" {
		subject = "Din invitation til et arbejdsområde hos Devantler Tech"
		intro = "Du er inviteret til et arbejdsområde i Devantler Techs kundeportal."
		label = "Arbejdsområde"
		action = "Brug din eksisterende konto. Har du allerede et arbejdsområde, så vælg Acceptér invitation under Arbejdsområder."
	}
	body := intro + " " + action
	if validWorkspaceDisplayName(workspaceName) {
		body = intro + "\n" + label + ": " + workspaceName + "\n" + action
	}
	// Stored notices carry a sign-in URL. The portal entry can reuse a valid customer session.
	entry := notice.signIn
	if root, ok := strings.CutSuffix(entry, "/sign-in"); ok {
		entry = root + "/?lang=" + cmp.Or(notice.lang, "en")
	}
	return mail.Message{ID: "workspace-invitation-" + hex.EncodeToString(token), To: notice.recipient,
		Subject: subject, Body: body + "\n\n" + entry + "\n\n" + mailContact(notice.lang) + "\n"}
}

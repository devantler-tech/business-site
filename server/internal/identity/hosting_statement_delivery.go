package identity

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
)

const hostingStatementResultTimeout = 5 * time.Second

type hostingStatementKey struct {
	reportID string
	revision int
}

func (s *Foundation) sendHostingStatements(ctx context.Context, conn *pgx.Conn, sender Mailer) error {
	if !s.hostingNoticesReady(ctx) {
		return nil
	}
	rows, err := conn.Query(ctx, `SELECT report_id,revision FROM portal_hosting_notice_statements
 WHERE state='pending' AND attempt_count<3
 ORDER BY attempt_count>0,state_changed_at,report_id,revision LIMIT 20`)
	if err != nil {
		return errTriageStorage
	}
	statements, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (hostingStatementKey, error) {
		var key hostingStatementKey
		err := row.Scan(&key.reportID, &key.revision)
		return key, err
	})
	if err != nil {
		return errTriageStorage
	}
	var failures error
	for _, key := range statements {
		if !s.hostingNoticesReady(ctx) {
			break
		}
		failures = errors.Join(failures, s.sendHostingStatement(ctx, conn, sender, key))
	}
	return failures
}

func (s *Foundation) sendHostingStatement(ctx context.Context, conn *pgx.Conn, sender Mailer, key hostingStatementKey) error {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	// Commit the reservation before making any call to the mail server. A crash
	// or lost reply leaves the attempt visible for operator follow-up.
	reserved, err := conn.Exec(ctx, `UPDATE portal_hosting_notice_statements SET attempt_count=attempt_count+1,state='unconfirmed',state_changed_at=clock_timestamp()
 WHERE report_id=$1 AND revision=$2 AND state='pending' AND attempt_count<3`, key.reportID, key.revision)
	if err != nil {
		return errTriageStorage
	}
	if reserved.RowsAffected() == 0 {
		return nil
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return errTriageStorage
	}
	defer func() {
		cleanup, finish := context.WithTimeout(context.WithoutCancel(ctx), hostingStatementResultTimeout)
		defer finish()
		_ = tx.Rollback(cleanup)
	}()
	if err := lockHostingDecision(ctx, tx, key.reportID); err != nil {
		return err
	}
	message, ready, err := s.reviewedHostingStatement(ctx, tx, key)
	if err != nil {
		return err
	}
	state := "blocked"
	var sendErr error
	if ready {
		state = "pending"
		if s.hostingNoticesReady(ctx) {
			sendErr = sender.Send(ctx, message)
			if errors.Is(sendErr, mail.ErrDeliveryUnconfirmed) {
				return sendErr
			}
			if sendErr == nil {
				state = "sent"
			}
		}
	}
	// SMTP can consume the whole attempt deadline. Reserve separate time to
	// record a definite outcome while the case and contact are still locked.
	resultCtx, finish := context.WithTimeout(context.WithoutCancel(ctx), hostingStatementResultTimeout)
	defer finish()
	if _, err := tx.Exec(resultCtx, `UPDATE portal_hosting_notice_statements SET state=$3,state_changed_at=clock_timestamp()
 WHERE report_id=$1 AND revision=$2 AND state='unconfirmed'`, key.reportID, key.revision, state); err != nil {
		return errTriageStorage
	}
	return errors.Join(sendErr, tx.Commit(resultCtx))
}

func (s *Foundation) reviewedHostingStatement(ctx context.Context, tx pgx.Tx, key hostingStatementKey) (mail.Message, bool, error) {
	message := mail.Message{ID: "hosting-statement-" + key.reportID + "-" + strconv.Itoa(key.revision)}
	var recipientHash []byte
	// The contact stays locked through the bounded send. The case advisory lock
	// also orders this attempt against recording a newer decision.
	err := tx.QueryRow(ctx, `SELECT c.email,s.recipient_sha256,s.subject,s.body
 FROM portal_hosting_notice_statements s JOIN portal_contacts c ON c.client_id=s.workspace_id
 JOIN portal_workspaces w ON w.id=s.workspace_id
 WHERE s.report_id=$1 AND s.revision=$2 AND s.state='unconfirmed' AND c.email_verified AND c.revision=s.contact_revision
 AND NOT EXISTS(SELECT 1 FROM portal_hosting_notice_decisions later WHERE later.report_id=s.report_id AND later.revision>s.revision)
 AND NOT EXISTS(SELECT 1 FROM portal_workspace_settings ws WHERE ws.workspace_id=w.id AND ws.closed_at IS NOT NULL)
 AND EXISTS(SELECT 1 FROM portal_memberships m WHERE m.client_id=w.id AND m.issuer=$3 AND m.role='client' AND NOT m.revoked)
 FOR SHARE OF c`, key.reportID, key.revision, s.broker.issuer).
		Scan(&message.To, &recipientHash, &message.Subject, &message.Body)
	if errors.Is(err, pgx.ErrNoRows) {
		return mail.Message{}, false, nil
	}
	if err != nil {
		return mail.Message{}, false, errTriageStorage
	}
	return message, contactEmail(message.To) && bytes.Equal(recipientHash, digest(message.To)), nil
}

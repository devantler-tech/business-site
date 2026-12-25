package identity

// cspell:words tilføje

import (
	"context"
	"errors"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
)

type hostingNoticeReceipt struct {
	reportID, locale, recipient string
}

// Limit mail to each address without making the public form reveal reception
// or delivery activity. Held messages count as potentially sent.
const hostingReceiptMailboxHasRoom = `(SELECT count(*) FROM portal_hosting_notice_receipts previous
 JOIN portal_issue_reports source ON source.id=previous.report_id
 WHERE lower(source.reporter_email)=lower(r.reporter_email)
 AND (previous.sent_at IS NOT NULL OR previous.submission_unconfirmed)
 AND coalesce(previous.sent_at,previous.last_attempt_at)>statement_timestamp()-interval '1 minute')<3`

func (s *Foundation) sendHostingNoticeReceipts(ctx context.Context, conn *pgx.Conn, sender Mailer) error {
	if !s.hostingNoticesReady(ctx) {
		return nil
	}
	rows, err := conn.Query(ctx, `SELECT r.id,r.locale,r.reporter_email
 FROM portal_hosting_notice_receipts n JOIN portal_issue_reports r ON r.id=n.report_id
 WHERE r.kind='hosting' AND r.reporter_email<>'' AND n.sent_at IS NULL
 AND NOT n.submission_unconfirmed AND n.attempt_count<3 AND `+hostingReceiptMailboxHasRoom+`
 ORDER BY n.last_attempt_at NULLS FIRST,r.received_at,r.id LIMIT 20`)
	if err != nil {
		return errTriageStorage
	}
	receipts, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (hostingNoticeReceipt, error) {
		var receipt hostingNoticeReceipt
		err := row.Scan(&receipt.reportID, &receipt.locale, &receipt.recipient)
		return receipt, err
	})
	if err != nil {
		return errTriageStorage
	}
	var failures error
	for _, receipt := range receipts {
		if !s.hostingNoticesReady(ctx) {
			break
		}
		failures = errors.Join(failures, s.sendHostingNoticeReceipt(ctx, conn, sender, receipt))
	}
	return failures
}

func (s *Foundation) sendHostingNoticeReceipt(ctx context.Context, conn *pgx.Conn, sender Mailer, receipt hostingNoticeReceipt) error {
	delivery, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	// Commit the attempt first. A lost SMTP reply or receipt write leaves the
	// notice held for the operator to check instead of sending it twice.
	claimed, err := conn.Exec(delivery, `UPDATE portal_hosting_notice_receipts n
 SET attempt_count=n.attempt_count+1,last_attempt_at=clock_timestamp(),submission_unconfirmed=true
 FROM portal_issue_reports r WHERE r.id=n.report_id AND r.kind='hosting' AND r.reporter_email<>''
 AND n.report_id=$1 AND n.sent_at IS NULL AND NOT n.submission_unconfirmed AND n.attempt_count<3
 AND `+hostingReceiptMailboxHasRoom, receipt.reportID)
	if err != nil {
		return errTriageStorage
	}
	if claimed.RowsAffected() != 1 {
		return nil
	}
	sendErr := ErrDenied
	if s.hostingNoticesReady(delivery) {
		sendErr = sender.Send(delivery, receipt.message())
	}
	if errors.Is(sendErr, mail.ErrDeliveryUnconfirmed) {
		return sendErr
	}
	if _, err := conn.Exec(ctx, `UPDATE portal_hosting_notice_receipts
 SET sent_at=CASE WHEN $2 THEN clock_timestamp() ELSE NULL END,submission_unconfirmed=false
 WHERE report_id=$1 AND submission_unconfirmed`, receipt.reportID, sendErr == nil); err != nil {
		return errTriageStorage
	}
	return sendErr
}

func (r hostingNoticeReceipt) message() mail.Message {
	subject := "We received your report"
	body, next := "Devantler Tech received a report submitted with this email address.\n\nReference ",
		"We review the report and email you our decision. If you have questions or something to add, write to ned@devantler.tech with the reference."
	if r.locale == "da" {
		subject = "Vi har modtaget din indberetning"
		body, next = "Devantler Tech har modtaget en indberetning med denne e-mailadresse.\n\nReference ",
			"Vi vurderer indberetningen og sender dig vores beslutning på e-mail. Har du spørgsmål eller noget at tilføje, så skriv til ned@devantler.tech med referencen."
	}
	return mail.Message{ID: "hosting-notice-" + r.reportID, To: r.recipient, Subject: subject, Body: body + r.reportID + "\n\n" + next + "\n"}
}

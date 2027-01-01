package identity

// cspell:words derefter ordrer gældende frister beholde datoen slettet

import (
	"context"
	"encoding/hex"
	"errors"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
)

// The stored deadline is the last day, including across clock changes.
// A late first pass or changed address always gets advance notice.
func expiryDate(deadline time.Time, today string) string {
	day, _ := time.Parse(time.DateOnly, today)
	return max(retentionLastDay(deadline.In(copenhagen).AddDate(0, 0, 1)), day.AddDate(0, 0, 7).Format(time.DateOnly))
}

func sendExpiryWarning(ctx context.Context, conn *pgx.Conn, m Mailer, item expiryCandidate, to, lang, today string, binding []byte) error {
	date := expiryDate(item.deadline, today)
	reserved, err := conn.Exec(ctx, `UPDATE portal_account_expiry_warnings
 SET state='unconfirmed',binding=$2,delete_on=$3,retry_at=now()
 WHERE membership_event=$1 AND state<>'unconfirmed'`, item.event, binding, date)
	if err != nil || reserved.RowsAffected() != 1 {
		return errTriageStorage
	}
	message := expiryWarning(to, lang, date)
	message.ID = "account-warning-" + hex.EncodeToString(digest(item.event + string(binding))[:16])
	return sendExpiryMail(ctx, m, message, "state='sent'", func(set string) error {
		return recordMailOutcome(ctx, conn, `UPDATE portal_account_expiry_warnings SET `+set+` WHERE membership_event=$1`, item.event)
	})
}

func (s *Foundation) sendExpiryReceipt(ctx context.Context, conn *pgx.Conn, m Mailer, issuer, subject string) error {
	if !s.accountExpiryReady(ctx) {
		return nil
	}
	var event, to, lang string
	var confirmed time.Time
	err := conn.QueryRow(ctx, `UPDATE portal_account_expiry_receipts r SET state='unconfirmed',retry_at=now()
 FROM portal_customer_deletions d WHERE d.issuer=$1 AND d.subject=$2 AND d.confirmed_at IS NOT NULL
 AND (r.issuer,r.subject)=(d.issuer,d.subject) AND r.state='queued'
 RETURNING r.membership_event::text,r.recipient,r.language,d.confirmed_at`, issuer, subject).Scan(&event, &to, &lang, &confirmed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	message := expiryReceipt(to, lang, retentionLastDay(confirmed))
	message.ID = "account-deleted-" + hex.EncodeToString(digest(event)[:16])
	return sendExpiryMail(ctx, m, message, "state='sent',recipient=NULL", func(set string) error {
		return recordMailOutcome(ctx, conn, `UPDATE portal_account_expiry_receipts SET `+set+` WHERE membership_event=$1`, event)
	})
}

// Reserve before submission. Never infer that an interrupted or ambiguous
// submission succeeded, or automatically send a second copy.
func sendExpiryMail(ctx context.Context, m Mailer, message mail.Message, accepted string, update func(string) error) error {
	err := m.Send(ctx, message)
	if errors.Is(err, mail.ErrDeliveryUnconfirmed) {
		return err
	}
	if err != nil {
		return errors.Join(err, update(`state='queued',failed_attempts=least(failed_attempts+1,4),
 retry_at=clock_timestamp()+`+mailRetryDelay))
	}
	return update(accepted)
}

func expiryWarning(to, lang, date string) mail.Message {
	if lang == "da" {
		return mail.Message{To: to, Subject: "Din konto i Devantler Techs portal slettes den " + date, Body: `Du har ikke længere adgang til et arbejdsområde. Vi sletter din loginkonto den ` + date + ` (dansk tid). Derefter kan du ikke længere logge ind med kontoen. Dine tidligere ordrer og fakturaer gemmes efter de gældende frister.

Vil du beholde kontoen? Svar på denne mail, eller skriv til ned@devantler.tech i god tid inden datoen, så vi kan invitere dig igen. Log ind med invitationen for at beholde adgangen. Har du ikke brug for kontoen, skal du ikke gøre noget.

Venlig hilsen
Devantler Tech
`}
	}
	return mail.Message{To: to, Subject: "Your Devantler Tech portal account is scheduled for deletion on " + date, Body: `You no longer have access to a workspace. We will delete your portal sign-in account on ` + date + ` (Copenhagen time). You will no longer be able to sign in with this account. Previous orders and invoices follow their own retention periods.

Want to keep your account? Reply to this email or write to ned@devantler.tech before that date so we have time to invite you again. Sign in with the new invitation to keep access. If you no longer need the account, you don’t need to do anything.

Kind regards
Devantler Tech
`}
}

func expiryReceipt(to, lang, date string) mail.Message {
	if lang == "da" {
		return mail.Message{To: to, Subject: "Din konto i Devantler Techs portal er slettet", Body: `Vi har slettet din loginkonto i portalen den ` + date + `. Du kan ikke længere logge ind med den. Dine tidligere ordrer og fakturaer gemmes efter de gældende frister.

Vil du arbejde sammen med Devantler Tech igen? Skriv til ned@devantler.tech, så kan vi sende dig en ny invitation. Du skal oprette en ny konto for at bruge portalen igen.

Venlig hilsen
Devantler Tech
`}
	}
	return mail.Message{To: to, Subject: "Your Devantler Tech portal account has been deleted", Body: `We deleted your portal sign-in account on ` + date + `. You can no longer sign in with it. Previous orders and invoices follow their own retention periods.

Want to work with Devantler Tech again? Write to ned@devantler.tech so we can send you a new invitation. You’ll need to set up a new account to use the portal again.

Kind regards
Devantler Tech
`}
}

package identity

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

var errAccountExpiry = errors.New("portal account expiry needs attention")

func (s *Foundation) accountExpiryReady(ctx context.Context) bool {
	if s.customers == nil || s.customerDeletion == nil || s.customerDeletionJournal == nil || s.sender() == nil ||
		!s.OperatorsLinked() || !s.ready(ctx) || s.broker.issuer != customeridentity.PortalIssuer {
		return false
	}
	for _, key := range []string{"portal-account-expiry", "portal-account-expiry-warning", "portal-account-expiry-receipt"} {
		on, err := s.flags.BooleanValue(ctx, key, false, openfeature.NewEvaluationContext("", nil))
		if err != nil || !on {
			return false
		}
	}
	return s.ready(ctx) && ctx.Err() == nil
}

// Only actual closures can start automation. Recompute the latest closure,
// access and staff exclusions under the same lock as sign-in and invitations.
// The separate read-only retention check never supplies deletion authority.
const eligibleExpiry = `person.unused AND person.deadline IS NOT NULL AND` + retentionCustomerOnlySQL

// Use the same selection for discovery and the locked recheck. An earlier
// closure must not make a returned customer appear in every worker pass.
const dueExpiry = ` FROM facts person LEFT JOIN portal_account_expiry_warnings w USING(membership_event)
 WHERE ` + eligibleExpiry + `
 AND (person.deadline AT TIME ZONE 'Europe/Copenhagen')::date<=$5::date+7
 AND (w.state IS NULL OR w.retry_at<=now() AND (w.state='queued' OR w.state='sent' AND w.delete_on<=$5))
 AND NOT EXISTS (SELECT 1 FROM portal_customer_deletions d WHERE d.issuer=$1 AND d.subject=person.subject)`

// A missing or unverified account must not keep the next customer waiting.
// Give failed directory and removal checks an hour before another attempt.
const expiryWork = `WITH facts AS (WITH people AS (
 SELECT DISTINCT t.subject
 FROM portal_customer_account_closures c
 JOIN portal_membership_transitions t ON t.incarnation=c.membership_event
 WHERE t.issuer=$1 AND t.subject<>ALL($2::text[]) AND (c.remove_by AT TIME ZONE 'Europe/Copenhagen')::date <= $5::date+7
 )` + retentionFactsForPeople + `)
 SELECT subject FROM (
 SELECT person.subject,w.retry_at` + dueExpiry + `
 UNION ALL
 SELECT subject,retry_at FROM portal_account_expiry_receipts
 WHERE issuer=$1 AND state='queued' AND retry_at<=now()
 ) work ORDER BY retry_at NULLS FIRST,subject`

func (s *Foundation) processAccountExpiries(ctx context.Context, m Mailer, now time.Time) error {
	if !s.accountExpiryReady(ctx) {
		return nil
	}
	today := retentionLastDay(now)
	protected := []string{previewSubject}
	for operator := range s.operators {
		protected = append(protected, operator)
	}
	rows, err := s.pool.Query(ctx, expiryWork, s.broker.issuer, protected, operatorWorkspace, previewWorkspace, today)
	if err != nil {
		return errTriageStorage
	}
	subjects, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return errTriageStorage
	}
	return sendEachMail(ctx, subjects, s.accountExpiryReady, func(subject string) error {
		if subject == previewSubject || !s.isCustomerSignIn(subject) || customerAccountID(subject) == "" {
			return nil
		}
		connection, release, err := s.customerIdentityConnection(ctx, subject)
		if err != nil {
			return errTriageStorage
		}
		defer release()
		// Keep provider, journal, database and mail diagnostics out of RunMail.
		if err = s.expireAccount(ctx, connection.Conn(), m, subject, today); err != nil {
			return errAccountExpiry
		}
		return nil
	})
}

type expiryCandidate struct {
	event            string
	closed, deadline time.Time
	warned           bool
	binding          []byte
}

// A second replica may have finished, or access may have changed, since
// discovery. A manual removal has no expiry receipt and is never resumed here.
func (s *Foundation) expireAccount(ctx context.Context, conn *pgx.Conn, m Mailer, subject, today string) error {
	issuer := s.broker.issuer
	var requested bool
	if err := conn.QueryRow(ctx, `SELECT `+customerDeletionExists, issuer, subject).Scan(&requested); err != nil {
		return err
	}
	if !requested {
		staged, err := s.warnOrStageExpiry(ctx, conn, m, subject, today)
		if err != nil || !staged {
			return err
		}
	}
	var event, warned string
	var confirmed bool
	err := conn.QueryRow(ctx, `SELECT r.membership_event::text,r.recipient,d.confirmed_at IS NOT NULL
 FROM portal_account_expiry_receipts r JOIN portal_customer_deletions d USING(issuer,subject)
 WHERE r.issuer=$1 AND r.subject=$2 AND r.state='queued' AND r.retry_at<=now()`, issuer, subject).Scan(&event, &warned, &confirmed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if !confirmed {
		if _, err = conn.Exec(ctx, `UPDATE portal_account_expiry_receipts SET retry_at=now()+interval '1 hour' WHERE membership_event=$1`, event); err != nil {
			return err
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(ctx) }()
		allowed := func() bool {
			return s.accountExpiryReady(ctx) && s.expiryDue(ctx, tx, subject, event, today)
		}
		if err = s.finishCustomerDeletion(ctx, tx, issuer, subject, customerAccountID(subject), warned, allowed); err != nil {
			return err
		}
	}
	return s.sendExpiryReceipt(ctx, conn, m, issuer, subject)
}

func (s *Foundation) expiryDue(ctx context.Context, tx pgx.Tx, subject, event, today string) bool {
	var due bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM (`+customerRetentionFactsSQL+`) person WHERE `+eligibleExpiry+`
 AND person.membership_event=$5 AND (person.deadline AT TIME ZONE 'Europe/Copenhagen')::date<$6::date
 AND EXISTS (SELECT 1 FROM portal_account_expiry_warnings w
 WHERE w.membership_event=$5 AND w.state='sent' AND w.delete_on<=$6))`,
		s.broker.issuer, []string{subject}, operatorWorkspace, previewWorkspace, event, today).Scan(&due)
	return err == nil && due
}

func (s *Foundation) warnOrStageExpiry(ctx context.Context, conn *pgx.Conn, m Mailer, subject, today string) (bool, error) {
	issuer, id := s.broker.issuer, customerAccountID(subject)
	var item expiryCandidate
	err := conn.QueryRow(ctx, `WITH facts AS (`+customerRetentionFactsSQL+`)
 SELECT person.membership_event::text,person.removed_at,person.deadline,coalesce(w.state='sent',false),w.binding`+dueExpiry,
		issuer, []string{subject}, operatorWorkspace, previewWorkspace, today).Scan(&item.event, &item.closed, &item.deadline, &item.warned, &item.binding)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err = conn.Exec(ctx, `INSERT INTO portal_account_expiry_warnings(membership_event,retry_at) VALUES($1,now()+interval '1 hour')
 ON CONFLICT(membership_event) DO UPDATE SET retry_at=excluded.retry_at`, item.event); err != nil {
		return false, err
	}
	account, err := s.customers.Account(ctx, id)
	if err != nil || account.ID != id || !account.EmailVerified {
		return false, ErrDenied
	}
	to, err := mail.DeliveryAddress(account.Email)
	if err != nil {
		return false, err
	}
	target, err := s.customerDeletion.AuthorizeDeletion(ctx, id)
	if err != nil || !validCustomerDeletionTarget(target, id) || target.CreatedAt.After(item.closed) || !s.accountExpiryReady(ctx) {
		return false, ErrDenied
	}
	lang := "en"
	if language, _, _ := strings.Cut(strings.ToLower(account.PreferredLanguage), "-"); language == "da" {
		lang = "da"
	}
	binding := digest(strings.Join([]string{issuer, subject, target.Organization, target.CreatedAt.UTC().Format(time.RFC3339Nano), to}, "\x00"))
	if !item.warned || !bytes.Equal(item.binding, binding) {
		return false, sendExpiryWarning(ctx, conn, m, item, to, lang, today, binding)
	}

	// Freeze the verified recipient in the request transaction. The directory
	// can disappear even if the provider's final reply or journal write is lost.
	tx, err := conn.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Serialize staging with the retention job's final history selection.
	if _, err := tx.Exec(ctx, "LOCK TABLE portal_account_expiry_receipts IN ROW EXCLUSIVE MODE"); err != nil {
		return false, err
	}
	if !s.expiryDue(ctx, tx, subject, item.event, today) {
		return false, ErrDenied
	}
	if err = recordCustomerDeletionRequest(ctx, tx, issuer, subject, target); err != nil {
		return false, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO portal_account_expiry_receipts(issuer,subject,membership_event,recipient,language)
 VALUES($1,$2,$3,$4,$5)`, issuer, subject, item.event, to, lang); err != nil {
		return false, err
	}
	if !s.accountExpiryReady(ctx) {
		return false, ErrDenied
	}
	return true, tx.Commit(ctx)
}

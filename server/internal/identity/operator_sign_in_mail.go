package identity

// cspell:words adgang adgange lukkede skal slettes brug

import (
	"context"
	"encoding/hex"
	"strconv"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
)

// signInMailEvery is how often the mail worker looks for closed sign-ins that are due.
// It reads the whole sign-in directory, and the deadline is a day.
const signInMailEvery = time.Hour

// signInMail tells the operator that closed sign-ins are due for deletion. It carries
// nothing about them: the operator finds them on the Customers page.
type signInMail struct {
	Subjects []string
	Days     []time.Time
}

// deleteOldSignInMails deletes the emails about everybody the portal no longer knows.
const deleteOldSignInMails = `DELETE FROM portal_operator_mails m WHERE m.kind='sign-in-due'
 AND NOT EXISTS (SELECT 1 FROM portal_membership_transitions t WHERE t.subject=m.subject)
 AND NOT EXISTS (SELECT 1 FROM portal_invitations i WHERE i.subject=m.subject)`

// queueSignInMail queues an email for every closed sign-in whose last day has come. They
// are the ones that the Customers page lists. One without a known date gives no email: the
// portal has no history of it, so the operator must first check that it's a customer's.
func (s *Foundation) queueSignInMail(ctx context.Context, conn *pgx.Conn) error {
	last := s.signInMailChecked.Load()
	if s.customers == nil || last != nil && time.Since(*last) < signInMailEvery {
		return nil
	}
	now := time.Now()
	// Also after a failure, so that a slow directory can't hold up the other emails.
	s.signInMailChecked.Store(&now)
	accounts, err := s.accountsToDelete(ctx, conn, "da")
	if err != nil {
		return errOperatorPageUnavailable
	}
	today := retentionLastDay(now)
	for _, account := range accounts {
		if account.DeleteBy == nil || account.DeletionDate() > today {
			continue
		}
		if _, err := conn.Exec(ctx, `INSERT INTO portal_operator_mails(kind,subject,due_on) VALUES('sign-in-due',$1,$2::date) ON CONFLICT DO NOTHING`,
			account.Subject, account.DeletionDate()); err != nil {
			return errTriageStorage
		}
	}
	return nil
}

// dueSignIns skips people who returned, left again with a later last day,
// or whose deletion has begun. Both delivery schedules use the same check.
func (s *Foundation) dueSignIns(ctx context.Context, conn *pgx.Conn) (signInMail, error) {
	var item signInMail
	if err := conn.QueryRow(ctx, `SELECT coalesce(array_agg(subject ORDER BY subject,due_on),'{}'),coalesce(array_agg(due_on ORDER BY subject,due_on),'{}')
 FROM portal_operator_mails WHERE kind='sign-in-due' AND state='queued' AND retry_at<=statement_timestamp()`).Scan(&item.Subjects, &item.Days); err != nil {
		return signInMail{}, errTriageStorage
	}
	if len(item.Subjects) == 0 {
		return signInMail{}, nil
	}
	rows, err := conn.Query(ctx, `SELECT person.subject,person.last_day FROM (`+customerRetentionFactsSQL+`) person
 WHERE person.unused AND person.last_day IS NOT NULL AND NOT EXISTS (SELECT 1 FROM portal_customer_deletions d WHERE d.issuer=$1 AND d.subject=person.subject)
 AND NOT ($5 AND EXISTS (SELECT 1 FROM portal_account_expiry_warnings w WHERE w.membership_event=person.membership_event
 AND w.state='sent' AND w.delete_on>=(now() AT TIME ZONE 'Europe/Copenhagen')::date)) AND`+retentionCustomerOnlySQL,
		s.broker.issuer, item.Subjects, operatorWorkspace, previewWorkspace, s.accountExpiryReady(ctx))
	if err != nil {
		return signInMail{}, errTriageStorage
	}
	var person string
	var last time.Time
	current := map[string]string{}
	if _, err = pgx.ForEachRow(rows, []any{&person, &last}, func() error {
		current[person] = retentionLastDay(last)
		return nil
	}); err != nil {
		return signInMail{}, errTriageStorage
	}
	var due signInMail
	for i, subject := range item.Subjects {
		if current[subject] == item.Days[i].Format(time.DateOnly) {
			due.Subjects, due.Days = append(due.Subjects, subject), append(due.Days, item.Days[i])
		}
	}
	return due, nil
}

func (s *Foundation) sendSignInMail(ctx context.Context, conn *pgx.Conn, m Mailer, portal, to string) error {
	due, err := s.dueSignIns(ctx, conn)
	if err != nil {
		return err
	}
	if len(due.Subjects) == 0 {
		return nil
	}
	return sendEachMail(ctx, []signInMail{due}, s.ready, func(item signInMail) error {
		return sendOperatorMessage(ctx, m, item.message(portal, to), func(set string) error {
			return recordMailOutcome(ctx, conn, `UPDATE portal_operator_mails SET `+set+`
 WHERE kind='sign-in-due' AND (subject,due_on) IN (SELECT * FROM unnest($1::text[],$2::date[]))`, item.Subjects, item.Days)
		})
	})
}

func (item signInMail) message(portal, to string) mail.Message {
	text := "En lukket adgang til portalen skal slettes nu."
	if len(item.Subjects) > 1 {
		text = strconv.Itoa(len(item.Subjects)) + " lukkede adgange til portalen skal slettes nu."
	}
	// A digest of the first one keeps the ID the same for a retry and says nothing about it.
	return mail.Message{ID: "operator-sign-in-due-" + hex.EncodeToString(digest(item.Subjects[0] + item.Days[0].Format(time.DateOnly))[:8]), To: to, Subject: "Lukkede adgange skal slettes",
		Body: text + " Log ind i portalen for at se mere.\n\n" + portal + strings.TrimPrefix(customerAccountsPath, "/portal") + "?lang=da\n"}
}

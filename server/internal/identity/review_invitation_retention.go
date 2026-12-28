package identity

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// reviewInvitationPeople lists everybody with a queued review invitation or an
// objection to one, for each issuer.
const reviewInvitationPeople = `SELECT issuer,array_agg(subject) FROM (
 SELECT issuer,subject FROM portal_review_invitation_queue
 UNION SELECT issuer,subject FROM portal_review_invitation_opt_outs) person
 GROUP BY issuer ORDER BY issuer`

// purgeReviewInvitations deletes the review invitation entries of everybody
// whose sign-in has reached its last day, by the same rule as the operator's
// list of sign-ins to delete. It doesn't wait for the sign-in itself, which a
// person deletes by hand. An objection stays until that day, so it still counts
// for somebody who comes back before it.
func purgeReviewInvitations(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return errTriageStorage
	}
	defer func() { _ = tx.Rollback(ctx) }()
	type issuerPeople struct {
		Issuer   string
		Subjects []string
	}
	rows, err := tx.Query(ctx, reviewInvitationPeople)
	if err != nil {
		return errors.Join(errTriageStorage, err)
	}
	people, err := pgx.CollectRows(rows, pgx.RowToStructByPos[issuerPeople])
	if err != nil {
		return errors.Join(errTriageStorage, err)
	}
	if len(people) == 0 {
		return nil
	}
	// As in purgeOne: nobody is invited or let in again until this commits.
	if _, err = tx.Exec(ctx, `LOCK TABLE portal_invitations, portal_memberships IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return errors.Join(errTriageStorage, err)
	}
	for _, group := range people {
		due, err := signInsPastLastDay(ctx, tx, group.Issuer, group.Subjects)
		if err != nil {
			return errors.Join(errTriageStorage, err)
		}
		for _, statement := range []string{
			`DELETE FROM portal_review_invitation_queue WHERE issuer=$1 AND subject=ANY($2::text[])`,
			`DELETE FROM portal_review_invitation_opt_outs WHERE issuer=$1 AND subject=ANY($2::text[])`,
		} {
			if _, err = tx.Exec(ctx, statement, group.Issuer, due); err != nil {
				return errors.Join(errTriageStorage, err)
			}
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return errTriageStorage
	}
	return nil
}

// signInsPastLastDay returns those of subjects that nobody uses any more and
// whose last day is today or earlier. Like the operator's list, it leaves out
// everybody with a history as staff. A sign-in without a known last day isn't among
// them either.
func signInsPastLastDay(ctx context.Context, tx pgx.Tx, issuer string, subjects []string) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT subject,last_day,now() FROM (`+customerRetentionFactsSQL+`) person
 WHERE unused AND last_day IS NOT NULL AND`+retentionCustomerOnlySQL+` ORDER BY subject`, issuer, subjects, operatorWorkspace, previewWorkspace)
	if err != nil {
		return nil, err
	}
	type lastDay struct {
		Subject string
		Day     time.Time
		Now     time.Time
	}
	records, err := pgx.CollectRows(rows, pgx.RowToStructByPos[lastDay])
	if err != nil {
		return nil, err
	}
	due := []string{}
	for _, record := range records {
		if retentionLastDay(record.Day) <= retentionLastDay(record.Now) {
			due = append(due, record.Subject)
		}
	}
	return due, nil
}

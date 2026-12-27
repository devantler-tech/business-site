package identity

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// HostingReportRetentionYears is how long a report of illegal content stays
// after its case closed, so that a complaint about the decision can be answered.
const HostingReportRetentionYears = 1

// closedHostingReports lists the reports of illegal content among $2, or all of
// them when it is NULL, whose case closed at the cutoff $1 or before. A case is
// closed once its newest decision is recorded, the reporter who left an address
// has been sent it, and a restricted customer has been sent the statement of
// reasons. Being told in another way counts as sent, at the end of that day. The
// last of those starts the clock, and a newer decision opens the case again. An
// unsent, blocked or unconfirmed message keeps the case open until a person has
// followed it up. So does a complaint, until a newer decision answers it.
const closedHostingReports = `SELECT r.id FROM portal_issue_reports r
 JOIN LATERAL (SELECT report_id,revision,outcome,recorded_at FROM portal_hosting_notice_decisions
   WHERE report_id=r.id ORDER BY revision DESC LIMIT 1) d ON true
 LEFT JOIN portal_hosting_notice_outcomes o ON o.report_id=d.report_id AND o.revision=d.revision
 LEFT JOIN portal_hosting_notice_statements s ON s.report_id=d.report_id AND s.revision=d.revision
 LEFT JOIN portal_hosting_notice_follow_ups rt ON rt.report_id=d.report_id AND rt.revision=d.revision AND rt.kind='reporter-told'
 LEFT JOIN portal_hosting_notice_follow_ups ct ON ct.report_id=d.report_id AND ct.revision=d.revision AND ct.kind='customer-told'
 WHERE r.kind='hosting' AND ($2::text[] IS NULL OR r.id=ANY($2))
 AND (r.reporter_email='' OR o.state='sent' OR rt.kind IS NOT NULL)
 AND (d.outcome='no-restriction' OR s.state='sent' OR ct.kind IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM portal_hosting_notice_follow_ups c
   WHERE c.report_id=d.report_id AND c.revision=d.revision AND c.kind='complaint')
 AND greatest(d.recorded_at,
   CASE WHEN o.state='sent' THEN o.state_changed_at ELSE (rt.happened_on+1)::timestamp AT TIME ZONE 'Europe/Copenhagen' END,
   CASE WHEN s.state='sent' THEN s.state_changed_at ELSE (ct.happened_on+1)::timestamp AT TIME ZONE 'Europe/Copenhagen' END)<=$1`

// PurgeClosedHostingReports deletes every report of illegal content whose case
// closed HostingReportRetentionYears before now, with its decisions and message
// records, and returns how many reports went. It deletes all of them or, on an
// error, none. It needs the migration role: the web runtime can delete no report.
func PurgeClosedHostingReports(ctx context.Context, pool *pgxpool.Pool, now time.Time) (int, error) {
	cutoff := now.AddDate(-HostingReportRetentionYears, 0, 0)
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return 0, errTriageStorage
	}
	defer func() { _ = tx.Rollback(ctx) }()
	rows, err := tx.Query(ctx, closedHostingReports+` ORDER BY r.id`, cutoff, nil)
	if err != nil {
		return 0, errors.Join(errTriageStorage, err)
	}
	reports, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, errors.Join(errTriageStorage, err)
	}
	if len(reports) == 0 {
		return 0, nil
	}
	// A new decision or complaint takes the same lock, so it is either seen by the check
	// below or waits and then finds no report.
	for _, report := range reports {
		if err := lockHostingDecision(ctx, tx, report); err != nil {
			return 0, err
		}
	}
	deleted, err := tx.Exec(ctx, `DELETE FROM portal_issue_reports WHERE id IN (`+closedHostingReports+`)`, cutoff, reports)
	if err != nil {
		return 0, errors.Join(errTriageStorage, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, errTriageStorage
	}
	return int(deleted.RowsAffected()), nil
}

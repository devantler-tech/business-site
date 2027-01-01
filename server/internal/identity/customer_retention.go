package identity

import (
	"context"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// CustomerRetentionReader has no provisioning, removal or journal operations.
type CustomerRetentionReader interface {
	CheckRetentionVisibility(context.Context, string) error
	RetentionPage(context.Context, uint64) ([]customeridentity.Account, uint64, error)
	NoProviderRoles(context.Context, string) (bool, error)
}

// CustomerRetention exposes no targets. Pending also covers requests whose
// original provider account has already disappeared.
type CustomerRetention struct {
	Inspected    int    `json:"inspected"`
	Protected    int    `json:"protected"`
	Upcoming     int    `json:"upcoming"`
	DueToday     int    `json:"dueToday"`
	Overdue      int    `json:"overdue"`
	Undated      int    `json:"undated"`
	Pending      int    `json:"pending"`
	NextActionOn string `json:"nextActionOn,omitempty"`
}

// NeedsAction reports deadlines due today or earlier and unresolved cases.
// It never grants permission to remove an account.
func (r CustomerRetention) NeedsAction() bool {
	return r.DueToday+r.Overdue+r.Undated+r.Pending > 0
}

func (r *CustomerRetention) record(today string, deadline *time.Time) {
	day := today
	if deadline == nil {
		r.Undated++
	} else {
		last := retentionLastDay(*deadline)
		switch {
		case last < today:
			r.Overdue++
		case last == today:
			r.DueToday++
		default:
			r.Upcoming++
			day = last
		}
	}
	if r.NextActionOn == "" || day < r.NextActionOn {
		r.NextActionOn = day
	}
}

// The directory is ordered by creation time. Overlap one account to detect a
// shifted boundary. Reject cycles and duplicates anywhere, not just within a page.
func walkCustomerAccounts(ctx context.Context, list func(context.Context, uint64) ([]customeridentity.Account, bool, error), visit func([]customeridentity.Account) error) error {
	seen := map[string]bool{}
	last := ""
	for offset := uint64(0); ; {
		if ctx.Err() != nil {
			return ErrDenied
		}
		page, more, err := list(ctx, offset)
		if err != nil || len(page) > customeridentity.AccountPageSize || more && len(page) < 2 {
			return ErrDenied
		}
		unread := page
		if last != "" {
			if len(page) < 2 || page[0].ID != last {
				return ErrDenied
			}
			unread = page[1:]
		}
		for _, account := range unread {
			if account.ID == "" || seen[account.ID] {
				return ErrDenied
			}
			seen[account.ID] = true
		}
		if len(unread) > 0 {
			if err := visit(unread); err != nil {
				return err
			}
		}
		if !more {
			return ctx.Err()
		}
		offset += uint64(len(page) - 1)
		last = page[len(page)-1].ID
	}
}

// removalRequests identifies the state of all removal requests. The portal only
// adds requests and confirms them, never deletes or reopens one, so both counts
// are equal only when nothing changed.
type removalRequests struct{ total, pending int }

func readRemovalRequests(ctx context.Context, db queryRower, issuer string) (time.Time, removalRequests, error) {
	var now time.Time
	var requests removalRequests
	err := db.QueryRow(ctx, `SELECT now(),count(*),count(*) FILTER (WHERE confirmed_at IS NULL) FROM portal_customer_deletions WHERE issuer=$1`, issuer).
		Scan(&now, &requests.total, &requests.pending)
	return now, requests, err
}

// CheckCustomerRetention takes one read-only portal snapshot and gives
// no result if a removal request changed while it read the directory. No result
// or continuation token survives a failed read. A retry starts at page zero.
func CheckCustomerRetention(ctx context.Context, pool *pgxpool.Pool, issuer string, operators []string, reader CustomerRetentionReader, control string) (CustomerRetention, error) {
	var empty CustomerRetention
	if issuer != customeridentity.PortalIssuer ||
		pool == nil || reader == nil || control == "" || ctx.Err() != nil {
		return empty, ErrDenied
	}
	f := New(pool, &Broker{issuer: issuer}, nil)
	if f.LinkOperators(operators) != nil {
		return empty, ErrDenied
	}
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return empty, ErrDenied
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var result CustomerRetention
	if !retentionReaderAllowed(ctx, tx, pool.Config().ConnConfig.User) || CheckSchemaCurrent(ctx, tx) != nil {
		return empty, ErrDenied
	}
	now, before, err := readRemovalRequests(ctx, tx, issuer)
	if err != nil || reader.CheckRetentionVisibility(ctx, control) != nil {
		return empty, ErrDenied
	}
	result.Pending = before.pending
	today := now.In(copenhagen).Format(time.DateOnly)
	if result.Pending > 0 {
		result.NextActionOn = today
	}
	var expected uint64
	var lookahead string
	list := func(ctx context.Context, offset uint64) ([]customeridentity.Account, bool, error) {
		page, total, err := reader.RetentionPage(ctx, offset)
		if offset == 0 {
			expected = total
		}
		const size = customeridentity.AccountPageSize
		if err != nil || total != expected || total < offset || uint64(len(page)) != min(total-offset, size+1) {
			return nil, false, ErrDenied
		}
		// The walker checks the last processed account at page[0]. The
		// provider also showed the next account, which must be page[1].
		if offset != 0 && (len(page) < 2 || page[1].ID != lookahead) {
			return nil, false, ErrDenied
		}
		if len(page) > size {
			lookahead = page[size].ID
			return page[:size], true, nil
		}
		return page, false, nil
	}
	err = walkCustomerAccounts(ctx, list, func(page []customeridentity.Account) error {
		result.Inspected += len(page)
		return f.checkRetentionPage(ctx, tx, reader, page, today, &result)
	})
	if err != nil || uint64(result.Inspected) != expected || reader.CheckRetentionVisibility(ctx, control) != nil || ctx.Err() != nil || tx.Rollback(ctx) != nil {
		return empty, ErrDenied
	}
	// The directory isn't part of the snapshot. A removal requested or
	// confirmed since then can hide its account from every page, so read the
	// requests again outside the snapshot and refuse a result that mixes both.
	_, after, err := readRemovalRequests(ctx, pool, issuer)
	if err != nil || after != before || ctx.Err() != nil {
		return empty, ErrDenied
	}
	return result, nil
}

// Read the stored instant exactly as the portal does, including across a
// change of clocks. The deadline already includes the retention interval.
func retentionLastDay(deadline time.Time) string {
	return deadline.In(copenhagen).Format(time.DateOnly)
}

// Keep the directory's retention facts independent of presentation. A
// suspended membership still protects the sign-in. Invitations cannot extend
// a former member's deadline. Withdrawal has no timestamp, so use the earliest
// possible day, seven days before expiration, for attention only. Select the
// latest removal first. On a tie a missing closure wins over a dated one.
const customerRetentionFactsSQL = `WITH people AS (SELECT unnest($2::text[]) AS subject)` + retentionFactsForPeople

const retentionFactsForPeople = `, ended AS (
 SELECT i.subject,max(CASE WHEN i.revoked THEN i.expires_at-interval '168 hours' ELSE i.expires_at END)+interval '720 hours' AS remove_by
 FROM portal_invitations i
 WHERE i.issuer=$1 AND i.subject IN (SELECT subject FROM people) AND (i.revoked OR i.expires_at<=now())
 GROUP BY i.subject
)
 SELECT person.subject, h.recorded_at IS NOT NULL AS former, h.remove_by AS deadline,h.incarnation AS membership_event,h.recorded_at AS removed_at,
 NOT EXISTS (SELECT 1 FROM portal_memberships m WHERE m.issuer=$1 AND m.subject=person.subject)
 AND NOT EXISTS (SELECT 1 FROM portal_invitations o WHERE o.issuer=$1 AND o.subject=person.subject AND NOT o.revoked AND o.expires_at>now()) AS unused,
 COALESCE(h.remove_by,h.recorded_at+interval '720 hours',e.remove_by) AS last_day
 FROM people AS person
 LEFT JOIN LATERAL (
  SELECT t.incarnation,t.recorded_at,c.remove_by
  FROM portal_membership_transitions t
  LEFT JOIN portal_customer_account_closures c ON c.membership_event=t.incarnation
  WHERE t.issuer=$1 AND t.subject=person.subject AND t.role='client'
   AND t.kind='delete' AND t.client_id NOT IN ($3,$4)
  ORDER BY t.recorded_at DESC,c.remove_by NULLS FIRST,t.incarnation LIMIT 1
 ) h ON true
 LEFT JOIN ended e ON e.subject=person.subject`

// A person whose history may involve staff or another sign-in service is never a
// candidate. The daily check and the Customers page share this rule.
const retentionCustomerOnlySQL = ` NOT EXISTS (SELECT 1 FROM portal_membership_transitions h WHERE h.subject=person.subject AND (h.issuer<>$1 OR h.role<>'client' OR h.client_id IN ($3,$4)))
 AND NOT EXISTS (SELECT 1 FROM portal_invitations i WHERE i.subject=person.subject AND (i.issuer<>$1 OR i.role<>'client' OR i.client_id IN ($3,$4)))
 AND NOT EXISTS (SELECT 1 FROM portal_memberships m WHERE m.subject=person.subject AND m.issuer<>$1)`

// Suppress requests already under way and histories that may involve staff.
// A confirmed identity reappearing after restore invalidates the run. Only
// the latest stored closure can clear a former member, never a display estimate.
const retentionCandidatesSQL = `WITH inventory AS (` + customerRetentionFactsSQL + `)
 SELECT person.subject, CASE WHEN person.former THEN person.deadline ELSE person.last_day END, d.confirmed_at IS NOT NULL AS reappeared
 FROM inventory AS person
 LEFT JOIN portal_customer_deletions d ON d.issuer=$1 AND d.subject=person.subject
 WHERE d.confirmed_at IS NOT NULL OR (person.unused AND d.subject IS NULL AND` + retentionCustomerOnlySQL + `)
 ORDER BY person.subject`

func (s *Foundation) checkRetentionPage(ctx context.Context, tx pgx.Tx, reader CustomerRetentionReader, page []customeridentity.Account, today string, result *CustomerRetention) error {
	subjects := make([]string, 0, len(page))
	for _, account := range page {
		subject := customeridentity.DexSubject(account.ID, customeridentity.ZitadelConnectorID)
		if s.isCustomerSignIn(subject) {
			subjects = append(subjects, subject)
		}
	}
	result.Protected += len(page)
	if len(subjects) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, retentionCandidatesSQL, s.broker.issuer, subjects, operatorWorkspace, previewWorkspace)
	if err != nil {
		return ErrDenied
	}
	type candidate struct {
		Subject    string
		Deadline   *time.Time
		Reappeared bool
	}
	records, err := pgx.CollectRows(rows, pgx.RowToStructByPos[candidate])
	if err != nil {
		return ErrDenied
	}
	for _, record := range records {
		if record.Reappeared {
			return ErrDenied
		}
		free, err := reader.NoProviderRoles(ctx, customerAccountID(record.Subject))
		if err != nil {
			return ErrDenied
		}
		if free {
			result.Protected--
			result.record(today, record.Deadline)
		}
	}
	return nil
}

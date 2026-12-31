package identity

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// WeeklyNumbers are business totals for the last seven full days in Denmark and the
// seven before them (#1835). They hold fixed names and whole numbers only, so
// nothing a customer wrote can reach whoever reads them.
type WeeklyNumbers struct {
	until time.Time // the first moment after the last week
	lines []weeklyLine
}

type weeklyLine struct {
	name  string
	known bool
	week  [2]int64 // the last week, then the one before
}

// Our own workspace buys nothing, and its orders have their own collection.
const (
	weeklyCustomer = `client_id NOT IN (SELECT workspace_id FROM portal_internal_funding_workspaces)`
	weeklyOrders   = `(SELECT * FROM portal_orders WHERE collection<>'internal' AND ` + weeklyCustomer + `) o`
	// A payment that paid for nothing was never counted as paid, and may be in another currency.
	weeklyFunded = `NOT EXISTS (SELECT 1 FROM portal_card_money u WHERE u.reference=m.reference AND u.kind='unfunded')`
)

// weeklyEvents are totals of what happened in a week: when, and how much of it.
// Amounts are in øre, and their names end with -dkk.
var weeklyEvents = []struct{ name, events string }{
	// A project that the operator starts for a customer is not demand. Its offer still counts.
	{"requests", `SELECT submitted_at,1 FROM portal_requests WHERE project_order_id IS NULL AND NOT started_by_operator AND ` + weeklyCustomer},
	{"pace-requests", `SELECT submitted_at,1 FROM portal_requests q WHERE project_order_id IS NOT NULL AND NOT ` + suggestionFeature + ` AND ` + weeklyCustomer},
	{"offers-shared", `SELECT recorded_at,1 FROM portal_proposal_visibility WHERE action='share' AND ` + weeklyCustomer},
	{"offers-accepted", `SELECT recorded_at,1 FROM portal_proposal_acceptances WHERE ` + weeklyCustomer},
	{"orders", `SELECT o.placed_at,1 FROM ` + weeklyOrders},
	{"orders-withdrawn", `SELECT w.withdrawn_at,1 FROM portal_order_withdrawals w JOIN ` + weeklyOrders + ` ON o.id=w.order_id`},
	// An operator verifies a delivery or marks the agreed work finished, often both. The
	// earlier of the two counts, and part of the work is not a delivery. Neither is an
	// application that already ran.
	{"orders-delivered", `SELECT least(h.verified_at,c.completed_at),1 FROM ` + weeklyOrders + `
 LEFT JOIN portal_project_handoffs h ON (h.request_id,h.client_id)=(o.request_id,o.client_id) AND h.outcome='complete'
 LEFT JOIN portal_order_completions c ON c.order_id=o.id WHERE NOT ` + takenOverOrder},
	{"paid-dkk", `SELECT c.settled_at,c.gross_minor FROM portal_order_charges c JOIN ` + weeklyOrders + ` ON o.id=c.order_id WHERE c.state='settled'`},
	// Each refund row holds the total refunded of its payment so far. Only a rise above what
	// was recorded before counts, so a total that arrives late moves no money between weeks.
	{"card-refunded-dkk", `SELECT m.recorded_at,greatest(m.amount_minor-coalesce(max(m.amount_minor) OVER (PARTITION BY m.reference
  ORDER BY m.recorded_at,m.amount_minor ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING),0),0)
 FROM portal_card_money m JOIN ` + weeklyOrders + ` ON o.id=m.order_id
 WHERE m.kind='returned' AND ` + weeklyFunded},
	{"card-lost-dkk", `SELECT m.recorded_at,m.amount_minor FROM portal_card_money m JOIN ` + weeklyOrders + ` ON o.id=m.order_id WHERE m.kind='lost' AND ` + weeklyFunded},
}

// weeklyAsked is one kind of software we don't build yet. A request counts when it came,
// and a question from an email or the contact form when the operator counted it.
const weeklyAsked = `SELECT submitted_at,1 FROM portal_requests WHERE ` + weeklyCustomer + `
  AND (id,client_id) IN (SELECT id,client_id FROM portal_asked_kinds WHERE kind='$kind')
 UNION ALL SELECT counted_at,1 FROM portal_asked_kinds WHERE client_id IS NULL AND kind='$kind'`

const weeklyEventTotals = `SELECT coalesce(sum(n) FILTER (WHERE at>=$2 AND at<$3),0)::bigint,coalesce(sum(n) FILTER (WHERE at>=$1 AND at<$2),0)::bigint
 FROM (%s) event(at,n)`

const weeklyWaiting = `WITH cutoffs AS (
 SELECT boundary FROM (VALUES ($2::timestamptz),($3::timestamptz)) AS weeks(boundary)
 WHERE boundary>$1::timestamptz
), waiting AS (
 SELECT boundary,
   visibility.action IS NULL AND NOT request.started_by_operator AND boundary >= (
    SELECT (updated.local_time + days.day_number * interval '1 day') AT TIME ZONE 'Europe/Copenhagen'
    FROM (SELECT coalesce(revision.recorded_at,request.submitted_at) AT TIME ZONE 'Europe/Copenhagen' AS local_time) updated
    CROSS JOIN generate_series(1,4) AS days(day_number)
    WHERE extract(isodow FROM updated.local_time + days.day_number * interval '1 day')<=5
    ORDER BY days.day_number LIMIT 1 OFFSET 1
   ) AS request_waiting,
   visibility.action='share' AND boundary >= visibility.recorded_at + interval '168 hours'
    AND NOT EXISTS (SELECT 1 FROM portal_proposal_acceptances accepted
     WHERE (accepted.request_id,accepted.client_id,accepted.proposal_version,accepted.visibility_event)=
      (request.id,request.client_id,visibility.proposal_version,visibility.event) AND accepted.recorded_at<boundary)
    AND NOT EXISTS (SELECT 1 FROM portal_proposal_declines declined
     WHERE (declined.request_id,declined.client_id,declined.proposal_version)=
      (request.id,request.client_id,visibility.proposal_version) AND declined.recorded_at<boundary) AS offer_waiting
 FROM cutoffs CROSS JOIN (SELECT * FROM portal_requests WHERE project_order_id IS NULL AND ` + weeklyCustomer + `) request
 LEFT JOIN LATERAL (
  SELECT revision,recorded_at FROM portal_request_revisions
  WHERE (request_id,client_id)=(request.id,request.client_id) AND recorded_at<boundary
  ORDER BY revision DESC LIMIT 1
 ) revision ON true
 LEFT JOIN LATERAL (
  SELECT visible.action,visible.recorded_at,visible.event,visible.proposal_version,proposal.request_revision
  FROM portal_proposal_visibility visible
  JOIN portal_proposals proposal ON (proposal.request_id,proposal.client_id,proposal.version)=
   (visible.request_id,visible.client_id,visible.proposal_version)
  WHERE (visible.request_id,visible.client_id)=(request.id,request.client_id) AND visible.recorded_at<boundary
  ORDER BY visible.event DESC LIMIT 1
 ) visibility ON visibility.request_revision=coalesce(revision.revision,0)
 WHERE request.submitted_at<boundary
  AND NOT EXISTS (SELECT 1 FROM portal_request_closures closed
   WHERE (closed.request_id,closed.client_id)=(request.id,request.client_id) AND closed.closed_at<boundary)
  AND NOT EXISTS (SELECT 1 FROM portal_workspace_settings workspace
   WHERE workspace.workspace_id=request.client_id AND workspace.closed_at<boundary)
  AND NOT EXISTS (SELECT 1 FROM portal_orders placed
   WHERE (placed.request_id,placed.client_id)=(request.id,request.client_id) AND placed.placed_at<boundary)
)
SELECT count(*) FILTER (WHERE boundary=$3 AND request_waiting),count(*) FILTER (WHERE boundary=$2 AND request_waiting),
 count(*) FILTER (WHERE boundary=$3 AND offer_waiting),count(*) FILTER (WHERE boundary=$2 AND offer_waiting)
FROM waiting`

// Hosting runs until somebody ends or withdraws it, and Pace while the customer's
// latest choice names a Pace. The day of the decision counts, not the last paid month.
const (
	hostingAt = `(o.placed_at<$at
 AND NOT EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=o.id AND w.withdrawn_at<$at)
 AND NOT EXISTS (SELECT 1 FROM portal_order_ends e WHERE e.order_id=o.id AND e.recorded_at<$at))`
	paceAt = hostingAt + ` AND coalesce(
 (SELECT p.addon_id FROM portal_pace_agreements p WHERE p.order_id=o.id AND p.accepted_at<$at
   AND NOT EXISTS (SELECT 1 FROM portal_pace_withdrawals w WHERE w.change_id=p.id AND w.withdrawn_at<$at)
  ORDER BY p.accepted_at DESC,p.id COLLATE "C" DESC LIMIT 1),
 (SELECT a.addon_id FROM portal_order_addons a WHERE a.order_id=o.id AND starts_with(a.addon_id,'pace-')
   AND NOT EXISTS (SELECT 1 FROM portal_addon_ends e WHERE (e.order_id,e.addon_id)=(a.order_id,a.addon_id) AND e.recorded_at<$at) LIMIT 1),
 'pace-none')<>'pace-none'`
	weeklyRunning = `SELECT count(*) FILTER (WHERE z),count(*) FILTER (WHERE y),
 count(*) FILTER (WHERE z AND NOT y),count(*) FILTER (WHERE y AND NOT x),
 count(*) FILTER (WHERE y AND NOT z),count(*) FILTER (WHERE x AND NOT y)
 FROM (SELECT %s AS x,%s AS y,%s AS z FROM ` + weeklyOrders + ` WHERE o.monthly_minor>0) s`
)

// ReadWeeklyNumbers reads every number on its own and read-only. One that can't be
// read stays unknown and doesn't stop the others.
func ReadWeeklyNumbers(ctx context.Context, db interface {
	Begin(context.Context) (pgx.Tx, error)
}, now time.Time) WeeklyNumbers {
	year, month, day := now.In(copenhagen).Date()
	report := WeeklyNumbers{until: time.Date(year, month, day, 0, 0, 0, 0, copenhagen)}
	read := func(sql string, names ...string) {
		lines := make([]weeklyLine, len(names))
		var into []any
		for i, name := range names {
			lines[i].name = name
			into = append(into, &lines[i].week[0], &lines[i].week[1])
		}
		known := false
		if tx, err := db.Begin(ctx); err == nil {
			if _, err = tx.Exec(ctx, "SET TRANSACTION READ ONLY"); err == nil {
				known = tx.QueryRow(ctx, sql, report.day(-14), report.day(-7), report.until).Scan(into...) == nil
			}
			known = tx.Rollback(ctx) == nil && known
		}
		for i := range lines {
			lines[i].known = known
		}
		report.lines = append(report.lines, lines...)
	}
	for _, total := range weeklyEvents {
		read(fmt.Sprintf(weeklyEventTotals, total.events), total.name)
	}
	read(weeklyWaiting, "requests-waiting", "offers-waiting")
	for _, kind := range askedKinds {
		read(fmt.Sprintf(weeklyEventTotals, strings.ReplaceAll(weeklyAsked, "$kind", string(kind))), "asked-"+string(kind))
	}
	for _, running := range []struct{ name, at string }{{"hosting", hostingAt}, {"pace", paceAt}} {
		at := func(moment string) string { return strings.ReplaceAll(running.at, "$at", moment) }
		read(fmt.Sprintf(weeklyRunning, at("$1"), at("$2"), at("$3")), running.name+"-running", running.name+"-started", running.name+"-ended")
	}
	return report
}

func (w WeeklyNumbers) day(offset int) time.Time { return w.until.AddDate(0, 0, offset) }

// Complete reports whether every number could be read.
func (w WeeklyNumbers) Complete() bool {
	for _, line := range w.lines {
		if !line.known {
			return false
		}
	}
	return len(w.lines) > 0
}

// String has the two weeks in its first line, then one number per line: its name, the
// last week and the week before.
func (w WeeklyNumbers) String() string {
	var out strings.Builder
	date := func(offset int) string { return w.day(offset).Format(time.DateOnly) }
	_, _ = fmt.Fprintf(&out, "weekly-numbers/v1 week=%s..%s before=%s..%s\n", date(-7), date(-1), date(-14), date(-8))
	for _, line := range w.lines {
		out.WriteString(line.name)
		for _, value := range line.week {
			switch {
			case !line.known:
				out.WriteString(" unknown")
			case strings.HasSuffix(line.name, "-dkk"):
				_, _ = fmt.Fprintf(&out, " %d.%02d", value/100, value%100)
			default:
				_, _ = fmt.Fprintf(&out, " %d", value)
			}
		}
		out.WriteByte('\n')
	}
	return out.String()
}

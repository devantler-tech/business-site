package identity

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const hostingDecisionAction = "hosting-reports.decision.record"
const hostingDecisionLock = 1869820536

type hostingNoticeDecision struct {
	Revision                                 int
	Outcome, Facts, Basis, Measure           string
	Redress, DeliveryStatus, StatementStatus string
	Recorded                                 time.Time
	// The days and notes the operator recorded afterwards; an empty day means none.
	ReporterToldOn, ReporterToldNote string
	CustomerToldOn, CustomerToldNote string
	ComplaintOn, ComplaintNote       string
}

func (d hostingNoticeDecision) Date() string {
	return d.Recorded.In(copenhagen).Format("2006-01-02 15:04")
}

func parseHostingDecision(r *http.Request) (string, hostingNoticeDecision, bool) {
	var d hostingNoticeDecision
	if !onlyFields(r, "report", "revision", "outcome", "facts", "basis", "measure", "redress") {
		return "", d, false
	}
	id := r.PostForm.Get("report")
	revision := r.PostForm.Get("revision")
	previous, err := strconv.ParseUint(revision, 10, 31)
	if !opaqueRequestID.MatchString(id) || err != nil || previous == 1<<31-1 || strconv.FormatUint(previous, 10) != revision {
		return "", d, false
	}
	d.Revision = int(previous) + 1
	d.Outcome = r.PostForm.Get("outcome")
	for _, field := range []struct {
		name     string
		value    *string
		limit    int
		required bool
	}{
		{"facts", &d.Facts, 2000, true},
		{"basis", &d.Basis, 600, d.Outcome == "restriction"},
		{"measure", &d.Measure, 900, d.Outcome == "restriction"},
		{"redress", &d.Redress, 1000, true},
	} {
		*field.value = strings.TrimSpace(strings.ReplaceAll(r.PostForm.Get(field.name), "\r\n", "\n"))
		if (field.required || *field.value != "") && !validRequestText(*field.value, field.limit, true) {
			return id, d, false
		}
	}
	return id, d, d.Outcome == "restriction" || d.Outcome == "no-restriction"
}

func (b *browser) recordHostingNoticeDecision(w http.ResponseWriter, r *http.Request) {
	var reportID string
	status, _ := b.operatorCall(r, hostingDecisionAction, func(ctx context.Context, _ string) ([]byte, error) {
		if humanOperatorAuthority(ctx) == nil {
			return nil, ErrDenied
		}
		id, decision, valid := parseHostingDecision(r)
		reportID = id
		if !valid {
			return nil, errOperatorInput
		}
		setOperatorTarget(ctx, id)
		return nil, b.saveHostingNoticeDecision(ctx, id, decision)
	})

	if status == http.StatusOK {
		b.redirectHostingDecisionCase(w, r, reportID)
		return
	}
	page := b.data(r, "hosting-decision-error", "", "")
	if status == http.StatusBadRequest {
		page.RequestID = reportID
	}
	if page.Lang == "da" {
		page.Title = "Beslutningen kunne ikke gemmes"
	} else {
		page.Title = "Could not record the decision"
	}
	page.Intro = ""
	b.renderPortalPage(w, status, page)
}

func (b *browser) redirectHostingDecisionCase(w http.ResponseWriter, r *http.Request, reportID string) {
	query := url.Values{"lang": {language(r)}, "report": {reportID}}
	http.Redirect(w, r, b.visible(hostingNoticeInbox)+"?"+query.Encode()+"#hosting-decisions", http.StatusSeeOther)
}

func (b *browser) saveHostingNoticeDecision(ctx context.Context, id string, d hostingNoticeDecision) error {
	tx, err := b.beginHostingDecisionMutation(ctx, id)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// The revision key arbitrates concurrent saves. After a conflict, a fresh
	// statement can distinguish an identical replay from a competing decision.
	result, err := tx.Exec(ctx, `INSERT INTO portal_hosting_notice_decisions(report_id,revision,outcome,facts,basis,measure,redress)
 SELECT $1,$2,$3,$4,$5,$6,$7
 WHERE EXISTS(SELECT 1 FROM portal_issue_reports WHERE id=$1 AND kind='hosting')
   AND coalesce((SELECT max(revision) FROM portal_hosting_notice_decisions WHERE report_id=$1),0)=$2-1
 ON CONFLICT(report_id,revision) DO NOTHING`, id, d.Revision, d.Outcome, d.Facts, d.Basis, d.Measure, d.Redress)
	if err != nil {
		return fmt.Errorf("record hosting decision: %w", err)
	}
	if result.RowsAffected() == 0 {
		var replay bool
		err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM portal_hosting_notice_decisions
 WHERE report_id=$1 AND revision=$2 AND outcome=$3 AND facts=$4 AND basis=$5 AND measure=$6 AND redress=$7)`,
			id, d.Revision, d.Outcome, d.Facts, d.Basis, d.Measure, d.Redress).Scan(&replay)
		if err != nil {
			return err
		}
		if !replay {
			return errOperatorInput
		}
	}
	if !b.operatorMutationAllowed(ctx, tx) {
		return ErrDenied
	}
	return tx.Commit(ctx)
}

func (b *browser) beginHostingDecisionMutation(ctx context.Context, id string) (pgx.Tx, error) {
	tx, err := b.foundation.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, errTriageStorage
	}
	if !b.operatorMutationAllowed(ctx, tx) {
		_ = tx.Rollback(ctx)
		return nil, ErrDenied
	}
	if err := lockHostingDecision(ctx, tx, id); err != nil {
		_ = tx.Rollback(ctx)
		return nil, err
	}
	return tx, nil
}

// The dispatcher claims the exact decision under the same short transaction
// lock. A commit before the claim can supersede an email still awaiting delivery.
func lockHostingDecision(ctx context.Context, tx pgx.Tx, id string) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1::int,hashtext($2))`, hostingDecisionLock, id); err != nil {
		return errTriageStorage
	}
	return nil
}

func (b *browser) hostingNoticeDecisions(ctx context.Context, id string) ([]hostingNoticeDecision, error) {
	rows, err := b.foundation.pool.Query(ctx, `SELECT d.revision,d.outcome,d.facts,d.basis,d.measure,d.redress,d.recorded_at,
 CASE WHEN o.report_id IS NULL THEN ''
      WHEN o.state='sent' THEN 'sent'
      WHEN o.state='pending' AND EXISTS(SELECT 1 FROM portal_hosting_notice_decisions later
           WHERE later.report_id=d.report_id AND later.revision>d.revision) THEN 'superseded'
      WHEN o.state='unconfirmed' OR o.attempt_count>=3 THEN 'follow-up'
      ELSE 'pending' END,
 CASE WHEN s.report_id IS NULL THEN ''
      WHEN s.state='sent' THEN 'sent'
      WHEN s.state IN ('pending','blocked') AND EXISTS(SELECT 1 FROM portal_hosting_notice_decisions later
           WHERE later.report_id=d.report_id AND later.revision>d.revision) THEN 'superseded'
      WHEN s.state='blocked' THEN 'blocked'
      WHEN s.state='unconfirmed' OR s.attempt_count>=3 THEN 'follow-up'
      ELSE 'pending' END,
 coalesce(rt.happened_on::text,''),coalesce(rt.note,''),coalesce(ct.happened_on::text,''),coalesce(ct.note,''),
 coalesce(c.happened_on::text,''),coalesce(c.note,'')
 FROM portal_hosting_notice_decisions d LEFT JOIN portal_hosting_notice_outcomes o USING(report_id,revision)
 LEFT JOIN portal_hosting_notice_statements s USING(report_id,revision)
 LEFT JOIN portal_hosting_notice_follow_ups rt ON rt.report_id=d.report_id AND rt.revision=d.revision AND rt.kind='reporter-told'
 LEFT JOIN portal_hosting_notice_follow_ups ct ON ct.report_id=d.report_id AND ct.revision=d.revision AND ct.kind='customer-told'
 LEFT JOIN portal_hosting_notice_follow_ups c ON c.report_id=d.report_id AND c.revision=d.revision AND c.kind='complaint'
 WHERE d.report_id=$1 ORDER BY d.revision DESC`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (hostingNoticeDecision, error) {
		var d hostingNoticeDecision
		err := row.Scan(&d.Revision, &d.Outcome, &d.Facts, &d.Basis, &d.Measure, &d.Redress, &d.Recorded, &d.DeliveryStatus, &d.StatementStatus,
			&d.ReporterToldOn, &d.ReporterToldNote, &d.CustomerToldOn, &d.CustomerToldNote, &d.ComplaintOn, &d.ComplaintNote)
		return d, err
	})
}

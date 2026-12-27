package identity

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

const hostingToldPath = hostingNoticeInbox + "/record-told"
const hostingComplaintPath = hostingNoticeInbox + "/record-complaint"
const hostingToldAction = "hosting-reports.told.record"
const hostingComplaintAction = "hosting-reports.complaint.record"

const (
	reporterTold     = "reporter-told"
	customerTold     = "customer-told"
	hostingComplaint = "complaint"
)

const hostingFollowUpNoteLimit = 500

// hostingFollowUp is one thing the operator records on the newest decision.
type hostingFollowUp struct {
	report, kind, day, note string
	revision                int
}

func (b *browser) recordHostingTold(w http.ResponseWriter, r *http.Request) {
	b.recordHostingFollowUp(w, r, hostingToldAction, reporterTold, customerTold)
}

func (b *browser) recordHostingComplaint(w http.ResponseWriter, r *http.Request) {
	b.recordHostingFollowUp(w, r, hostingComplaintAction, hostingComplaint)
}

func (b *browser) recordHostingFollowUp(w http.ResponseWriter, r *http.Request, action string, kinds ...string) {
	var reportID string
	status, body := b.operatorCall(r, action, func(ctx context.Context, _ string) ([]byte, error) {
		if humanOperatorAuthority(ctx) == nil {
			return nil, ErrDenied
		}
		followUp, valid := parseHostingFollowUp(r)
		if !valid || !slices.Contains(kinds, followUp.kind) {
			return nil, errOperatorInput
		}
		reportID = followUp.report
		setOperatorTarget(ctx, reportID)
		return nil, b.saveHostingFollowUp(ctx, followUp)
	})
	if status == http.StatusOK {
		b.redirectHostingDecisionCase(w, r, reportID)
		return
	}
	b.writeOperatorActionPage(w, r, status, body)
}

func parseHostingFollowUp(r *http.Request) (hostingFollowUp, bool) {
	var f hostingFollowUp
	if !onlyFields(r, "report", "revision", "kind", "day", "note") {
		return f, false
	}
	f.report, f.kind, f.day = r.PostForm.Get("report"), r.PostForm.Get("kind"), r.PostForm.Get("day")
	f.note = strings.TrimSpace(strings.ReplaceAll(r.PostForm.Get("note"), "\r\n", "\n"))
	rawRevision := r.PostForm.Get("revision")
	revision, err := strconv.ParseUint(rawRevision, 10, 31)
	if !opaqueRequestID.MatchString(f.report) || err != nil || revision == 0 || strconv.FormatUint(revision, 10) != rawRevision {
		return f, false
	}
	f.revision = int(revision)
	if (f.kind != hostingComplaint || f.note != "") && !validRequestText(f.note, hostingFollowUpNoteLimit, true) {
		return f, false
	}
	_, err = time.Parse(time.DateOnly, f.day)
	return f, err == nil && f.day <= copenhagenToday()
}

func copenhagenToday() string { return time.Now().In(copenhagen).Format(time.DateOnly) }

// saveHostingFollowUp accepts only the newest decision, a day it already existed on, and, for a
// person who was told in another way, a message that is no longer going to be sent by itself.
func (b *browser) saveHostingFollowUp(ctx context.Context, f hostingFollowUp) error {
	tx, err := b.beginHostingDecisionMutation(ctx, f.report)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, `INSERT INTO portal_hosting_notice_follow_ups(report_id,revision,kind,happened_on,note)
 SELECT d.report_id,d.revision,$3::text,$4::text::date,$5
 FROM portal_hosting_notice_decisions d JOIN portal_issue_reports r ON r.id=d.report_id
 LEFT JOIN portal_hosting_notice_outcomes o USING(report_id,revision)
 LEFT JOIN portal_hosting_notice_statements s USING(report_id,revision)
 WHERE d.report_id=$1 AND d.revision=$2 AND r.kind='hosting'
 AND $4::text::date>=(d.recorded_at AT TIME ZONE 'Europe/Copenhagen')::date
 AND NOT EXISTS(SELECT 1 FROM portal_hosting_notice_decisions later WHERE later.report_id=d.report_id AND later.revision>d.revision)
 AND CASE $3::text
   WHEN 'reporter-told' THEN o.state='unconfirmed' OR (o.state='pending' AND o.attempt_count>=3)
   WHEN 'customer-told' THEN s.state IN ('blocked','unconfirmed') OR (s.state='pending' AND s.attempt_count>=3)
   ELSE true END
 ON CONFLICT(report_id,revision,kind) DO NOTHING`, f.report, f.revision, f.kind, f.day, f.note)
	if err != nil {
		return errTriageStorage
	}
	// An identical retry is fine; a different one must not look saved.
	var saved bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM portal_hosting_notice_follow_ups
 WHERE report_id=$1 AND revision=$2 AND kind=$3 AND happened_on=$4::text::date AND note=$5)`,
		f.report, f.revision, f.kind, f.day, f.note).Scan(&saved); err != nil {
		return errTriageStorage
	}
	if !saved {
		return errOperatorInput
	}
	if !b.operatorMutationAllowed(ctx, tx) {
		return ErrDenied
	}
	return tx.Commit(ctx)
}

// UntoldParties names who still has to be told about the newest decision because its email failed.
func (p operatorIssueReportsPage) UntoldParties() []string {
	var kinds []string
	if len(p.Decisions) == 0 {
		return kinds
	}
	d := p.Decisions[0]
	if d.DeliveryStatus == "follow-up" && d.ReporterToldOn == "" {
		kinds = append(kinds, reporterTold)
	}
	if (d.StatementStatus == "follow-up" || d.StatementStatus == "blocked") && d.CustomerToldOn == "" {
		kinds = append(kinds, customerTold)
	}
	return kinds
}

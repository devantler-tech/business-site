package identity

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
)

const hostingNoticeOutcomePath = hostingNoticeInbox + "/send-outcome"
const hostingOutcomeAction = "hosting-reports.outcome.queue"

func (b *browser) queueHostingNoticeOutcome(w http.ResponseWriter, r *http.Request) {
	var reportID string
	status, body := b.operatorCall(r, hostingOutcomeAction, func(ctx context.Context, _ string) ([]byte, error) {
		if humanOperatorAuthority(ctx) == nil {
			return nil, ErrDenied
		}
		if !onlyFields(r, "report", "revision") {
			return nil, errOperatorInput
		}
		reportID = r.PostForm.Get("report")
		rawRevision := r.PostForm.Get("revision")
		revision, err := strconv.ParseUint(rawRevision, 10, 31)
		if !opaqueRequestID.MatchString(reportID) || err != nil || revision == 0 || strconv.FormatUint(revision, 10) != rawRevision {
			return nil, errOperatorInput
		}
		setOperatorTarget(ctx, reportID)
		return nil, b.saveHostingNoticeOutcome(ctx, reportID, int(revision))
	})
	if status == http.StatusOK {
		b.redirectHostingDecisionCase(w, r, reportID)
		return
	}
	b.writeOperatorActionPage(w, r, status, body)
}

func (b *browser) saveHostingNoticeOutcome(ctx context.Context, id string, revision int) error {
	tx, err := b.foundation.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return errTriageStorage
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if !b.operatorMutationAllowed(ctx, tx) {
		return ErrDenied
	}
	if err := lockHostingDecision(ctx, tx, id); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO portal_hosting_notice_outcomes(report_id,revision)
 SELECT d.report_id,d.revision FROM portal_hosting_notice_decisions d JOIN portal_issue_reports r ON r.id=d.report_id
 WHERE d.report_id=$1 AND d.revision=$2 AND r.kind='hosting' AND r.reporter_email<>''
 AND NOT EXISTS(SELECT 1 FROM portal_hosting_notice_decisions later WHERE later.report_id=d.report_id AND later.revision>d.revision)
 ON CONFLICT(report_id,revision) DO NOTHING`, id, revision)
	if err != nil {
		return errTriageStorage
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM portal_hosting_notice_outcomes WHERE report_id=$1 AND revision=$2)`,
		id, revision).Scan(&exists); err != nil {
		return errTriageStorage
	}
	if !exists {
		return errOperatorInput
	}
	if !b.operatorMutationAllowed(ctx, tx) {
		return ErrDenied
	}
	return tx.Commit(ctx)
}

type hostingNoticeOutcome struct {
	reportID, locale, recipient, outcome, redress string
	revision                                      int
}

// cspell:words besluttet begrænse indberettede indberetningens klager
func (o hostingNoticeOutcome) message() mail.Message {
	subject := "Decision on your report"
	outcome := "We decided to impose no restriction on the reported content."
	reference, redress := "Report reference", "How to challenge the decision"
	if o.outcome == "restriction" {
		outcome = "We decided to impose a restriction on the reported content."
	}
	if o.locale == "da" {
		subject = "Beslutning om din indberetning"
		outcome = "Vi har besluttet ikke at begrænse det indberettede indhold."
		if o.outcome == "restriction" {
			outcome = "Vi har besluttet at begrænse det indberettede indhold."
		}
		reference, redress = "Indberetningens reference", "Sådan klager du over beslutningen"
	}
	return mail.Message{
		ID: "hosting-outcome-" + o.reportID + "-" + strconv.Itoa(o.revision),
		To: o.recipient, Subject: subject,
		Body: outcome + "\n\n" + reference + ": " + o.reportID + "\n\n" + redress + "\n" + o.redress + "\n",
	}
}

func (s *Foundation) sendHostingNoticeOutcomes(ctx context.Context, conn *pgx.Conn, sender Mailer) error {
	if !s.hostingNoticesReady(ctx) {
		return nil
	}
	rows, err := conn.Query(ctx, `SELECT o.report_id,o.revision,r.locale,r.reporter_email,d.outcome,d.redress
 FROM portal_hosting_notice_outcomes o JOIN portal_hosting_notice_decisions d USING(report_id,revision)
 JOIN portal_issue_reports r ON r.id=o.report_id
 WHERE r.kind='hosting' AND r.reporter_email<>'' AND o.state='pending' AND o.attempt_count<3
 AND NOT EXISTS(SELECT 1 FROM portal_hosting_notice_decisions later WHERE later.report_id=o.report_id AND later.revision>o.revision)
 ORDER BY o.attempt_count>0,o.state_changed_at,o.report_id,o.revision LIMIT 20`)
	if err != nil {
		return errTriageStorage
	}
	outcomes, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (hostingNoticeOutcome, error) {
		var o hostingNoticeOutcome
		err := row.Scan(&o.reportID, &o.revision, &o.locale, &o.recipient, &o.outcome, &o.redress)
		return o, err
	})
	if err != nil {
		return errTriageStorage
	}
	var failures error
	for _, outcome := range outcomes {
		if !s.hostingNoticesReady(ctx) {
			break
		}
		failures = errors.Join(failures, s.sendHostingNoticeOutcome(ctx, conn, sender, outcome))
	}
	return failures
}

func (s *Foundation) sendHostingNoticeOutcome(ctx context.Context, conn *pgx.Conn, sender Mailer, outcome hostingNoticeOutcome) error {
	delivery, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	claimed, err := claimHostingNoticeOutcome(delivery, conn, outcome)
	if err != nil {
		return err
	}
	if !claimed {
		return nil
	}
	sendErr := ErrDenied
	if s.hostingNoticesReady(delivery) {
		sendErr = sender.Send(delivery, outcome.message())
	}
	if errors.Is(sendErr, mail.ErrDeliveryUnconfirmed) {
		return sendErr
	}
	state := "pending"
	if sendErr == nil {
		state = "sent"
	}
	if _, err := conn.Exec(ctx, `UPDATE portal_hosting_notice_outcomes SET state=$3,state_changed_at=clock_timestamp()
 WHERE report_id=$1 AND revision=$2 AND state='unconfirmed'`, outcome.reportID, outcome.revision, state); err != nil {
		return errTriageStorage
	}
	return sendErr
}

func claimHostingNoticeOutcome(ctx context.Context, conn *pgx.Conn, outcome hostingNoticeOutcome) (bool, error) {
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return false, errTriageStorage
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockHostingDecision(ctx, tx, outcome.reportID); err != nil {
		return false, err
	}
	// The batch may have selected an earlier revision. Reserve and commit before
	// SMTP so an uncertain submission stays visible without a second send.
	claimed, err := tx.Exec(ctx, `UPDATE portal_hosting_notice_outcomes o
 SET attempt_count=attempt_count+1,state='unconfirmed',state_changed_at=clock_timestamp()
 WHERE o.report_id=$1 AND o.revision=$2 AND o.state='pending' AND o.attempt_count<3
 AND NOT EXISTS(SELECT 1 FROM portal_hosting_notice_decisions later WHERE later.report_id=o.report_id AND later.revision>o.revision)`,
		outcome.reportID, outcome.revision)
	if err != nil {
		return false, errTriageStorage
	}
	if claimed.RowsAffected() != 1 {
		return false, nil
	}
	if err := tx.Commit(ctx); err != nil {
		return false, errTriageStorage
	}
	return true, nil
}

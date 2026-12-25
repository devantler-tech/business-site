package identity

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

const hostingNoticeStatementPath = hostingNoticeInbox + "/send-statement"
const hostingStatementAction = "hosting-reports.statement.queue"

func (b *browser) queueHostingNoticeStatement(w http.ResponseWriter, r *http.Request) {
	var reportID string
	status, body := b.operatorCall(r, hostingStatementAction, func(ctx context.Context, _ string) ([]byte, error) {
		operator := humanOperatorAuthority(ctx)
		if operator == nil {
			return nil, ErrDenied
		}
		if !onlyFields(r, "report", "revision", "workspace", "notice_lang", "fingerprint") {
			return nil, errOperatorInput
		}
		reportID = r.PostForm.Get("report")
		workspace, lang, fingerprint := r.PostForm.Get("workspace"), r.PostForm.Get("notice_lang"), r.PostForm.Get("fingerprint")
		rawRevision := r.PostForm.Get("revision")
		revision, err := strconv.ParseUint(rawRevision, 10, 31)
		if !opaqueRequestID.MatchString(reportID) || !validCustomerWorkspace(workspace) || (lang != "en" && lang != "da") ||
			err != nil || revision == 0 || strconv.FormatUint(revision, 10) != rawRevision || !validStatementFingerprint(fingerprint) {
			return nil, errOperatorInput
		}
		setOperatorTarget(ctx, reportID)
		return nil, b.saveHostingNoticeStatement(ctx, operator.principal, reportID, int(revision), workspace, lang, fingerprint)
	})
	if status == http.StatusOK {
		b.redirectHostingDecisionCase(w, r, reportID)
		return
	}
	b.writeOperatorActionPage(w, r, status, body)
}

func validStatementFingerprint(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func (b *browser) saveHostingNoticeStatement(ctx context.Context, operator Principal, id string, revision int, workspace, lang, fingerprint string) error {
	tx, err := b.beginHostingDecisionMutation(ctx, id)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	d, reporterEmail, err := currentHostingRestriction(ctx, tx, id, revision)
	if err != nil {
		return err
	}
	recipient, err := resolveHostingNoticeRecipient(ctx, tx, operator, workspace, true)
	if err != nil {
		return err
	}
	if recipient == nil {
		return errOperatorInput
	}
	msg := recipient.statement(id, lang, d)
	// Our own contact line may be the address a report was filed with.
	written := strings.TrimSuffix(msg.Body, mailContact(lang)+"\n")
	if (reporterEmail != "" && strings.Contains(strings.ToLower(written), strings.ToLower(reporterEmail))) ||
		recipient.statementFingerprint(lang, msg) != fingerprint {
		return errOperatorInput
	}
	var sameApproval bool
	err = tx.QueryRow(ctx, `WITH inserted AS (
 INSERT INTO portal_hosting_notice_statements(report_id,revision,workspace_id,contact_revision,recipient_sha256,locale,subject,body)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(report_id,revision) DO NOTHING RETURNING report_id
 ) SELECT EXISTS (SELECT 1 FROM inserted) OR EXISTS (SELECT 1 FROM portal_hosting_notice_statements
 WHERE report_id=$1 AND revision=$2 AND workspace_id=$3 AND contact_revision=$4 AND recipient_sha256=$5 AND locale=$6 AND subject=$7 AND body=$8)`,
		id, revision, recipient.WorkspaceID, recipient.ContactRevision, digest(msg.To), lang, msg.Subject, msg.Body).Scan(&sameApproval)
	if err != nil {
		return errTriageStorage
	}
	if !sameApproval {
		return errOperatorInput
	}
	if !b.operatorMutationAllowed(ctx, tx) {
		return ErrDenied
	}
	return tx.Commit(ctx)
}

func currentHostingRestriction(ctx context.Context, tx pgx.Tx, id string, revision int) (hostingNoticeDecision, string, error) {
	decision := hostingNoticeDecision{Revision: revision}
	var reporterEmail string
	err := tx.QueryRow(ctx, `SELECT d.facts,d.basis,d.measure,d.redress,r.reporter_email
 FROM portal_hosting_notice_decisions d JOIN portal_issue_reports r ON r.id=d.report_id
 WHERE d.report_id=$1 AND d.revision=$2 AND r.kind='hosting' AND d.outcome='restriction'
 AND NOT EXISTS(SELECT 1 FROM portal_hosting_notice_decisions later WHERE later.report_id=d.report_id AND later.revision>d.revision)`, id, revision).
		Scan(&decision.Facts, &decision.Basis, &decision.Measure, &decision.Redress, &reporterEmail)
	if errors.Is(err, pgx.ErrNoRows) {
		return decision, "", errOperatorInput
	}
	if err != nil {
		return decision, "", errTriageStorage
	}
	return decision, reporterEmail, nil
}

package identity

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
)

const hostingNoticeViewAction = "hosting-reports.view"
const issueReportViewAction = "issue-reports.view"
const issueReportPageSize = 30
const hostingNoticeRecipientPath = hostingNoticeInbox + "/find-customer"

type issueReportRow struct {
	ID, Host, Location, Reason, Name, Email, Locale, ReceiptStatus string
	Category                                                       reportCategory
	Received                                                       time.Time
}

func (r issueReportRow) Date() string { return r.Received.In(copenhagen).Format("2006-01-02 15:04") }

type operatorIssueReportsPage struct {
	pageData
	Reports             []issueReportRow
	Report              *issueReportRow
	Next                string
	IsProblem           bool
	Decisions           []hostingNoticeDecision
	DecisionRevision    int
	OutcomeEmailBody    string
	OutcomeEmailSubject string
	CustomerWorkspace   string
	NoticeLanguage      string
	CustomerRecipient   *hostingNoticeRecipient
	CustomerStatement   mail.Message
	StatementApproval   string
	Today               string
}

func (b *browser) operatorIssueReports(w http.ResponseWriter, r *http.Request) {
	kind, action := hostingReport, hostingNoticeViewAction
	if r.URL.Path == issueReportInbox {
		kind, action = problemReport, issueReportViewAction
	}
	status, body := b.operatorCall(r, action, func(ctx context.Context, workspace string) ([]byte, error) {
		operator := humanOperatorAuthority(ctx)
		if operator == nil {
			return nil, ErrDenied
		}
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(query["report"]) > 1 || len(query["after"]) > 1 || query.Has("workspace") {
			return nil, errOperatorInput
		}
		id, customerWorkspace, noticeLanguage := query.Get("report"), "", language(r)
		if r.URL.Path == hostingNoticeRecipientPath {
			if len(query) != 0 || !onlyFields(r, "report", "workspace", "notice_lang") {
				return nil, errOperatorInput
			}
			id, customerWorkspace = r.PostForm.Get("report"), r.PostForm.Get("workspace")
			noticeLanguage = r.PostForm.Get("notice_lang")
			if !opaqueRequestID.MatchString(id) || !validWorkspaceDisplayName(customerWorkspace) || (noticeLanguage != "en" && noticeLanguage != "da") {
				return nil, errOperatorInput
			}
		}
		page := operatorIssueReportsPage{pageData: b.operatorData(r, "operator-issue-reports", workspace), IsProblem: kind == problemReport, NoticeLanguage: noticeLanguage, Today: copenhagenToday()}
		if id != "" {
			if query.Has("after") || !opaqueRequestID.MatchString(id) {
				return nil, errOperatorInput
			}
			setOperatorTarget(ctx, id)
			var report issueReportRow
			err := b.foundation.pool.QueryRow(ctx, `SELECT r.id,r.received_at,r.category,r.location,r.reason,r.reporter_name,r.reporter_email,r.locale,
 CASE WHEN r.kind<>'hosting' OR r.reporter_email='' THEN ''
      WHEN n.sent_at IS NOT NULL THEN 'sent'
      WHEN n.report_id IS NULL OR n.submission_unconfirmed OR n.attempt_count>=3 THEN 'follow-up'
      ELSE 'pending' END
 FROM portal_issue_reports r LEFT JOIN portal_hosting_notice_receipts n ON r.id=n.report_id
 WHERE r.kind=$1 AND r.id=$2`, kind, id).
				Scan(&report.ID, &report.Received, &report.Category, &report.Location, &report.Reason, &report.Name, &report.Email, &report.Locale, &report.ReceiptStatus)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, errOperatorInput
			}
			if err != nil {
				return nil, err
			}
			page.Report = &report
			page.LanguageURL += "&report=" + id
			if kind == hostingReport {
				page.Decisions, err = b.hostingNoticeDecisions(ctx, id)
				if err != nil {
					return nil, err
				}
				if len(page.Decisions) > 0 {
					latest := page.Decisions[0]
					page.DecisionRevision = latest.Revision
					if latest.Outcome == "restriction" && customerWorkspace != "" {
						page.CustomerWorkspace = customerWorkspace
						page.CustomerRecipient, err = b.foundation.hostingNoticeRecipient(ctx, operator.principal, customerWorkspace)
						if err != nil {
							return nil, err
						}
						if page.CustomerRecipient != nil {
							page.CustomerStatement = page.CustomerRecipient.statement(id, noticeLanguage, latest)
							page.StatementApproval = page.CustomerRecipient.statementFingerprint(noticeLanguage, page.CustomerStatement)
						}
					}
					if report.Email != "" && latest.DeliveryStatus == "" {
						message := (hostingNoticeOutcome{reportID: report.ID, locale: report.Locale, recipient: report.Email,
							outcome: latest.Outcome, redress: latest.Redress, revision: latest.Revision}).message()
						page.OutcomeEmailBody = message.Body
						page.OutcomeEmailSubject = message.Subject
					}
				}
			}
		} else if err := b.listIssueReports(ctx, &page, kind, query.Get("after")); err != nil {
			return nil, err
		}
		var out bytes.Buffer
		err = b.templates().ExecuteTemplate(&out, "operator.html", page)
		return out.Bytes(), err
	})
	b.writeOperatorActionPage(w, r, status, body)
}

func (b *browser) listIssueReports(ctx context.Context, page *operatorIssueReportsPage, kind reportKind, after string) error {
	var cursor triageCursor
	if after != "" {
		var ok bool
		cursor, ok = parseTriageCursor(after)
		if !ok {
			return errOperatorInput
		}
	}
	rows, err := b.foundation.pool.Query(ctx, `SELECT id,received_at,category,location FROM portal_issue_reports
 WHERE kind=$1 AND ($2='' OR (received_at,id COLLATE "C")<($3::timestamptz,$2 COLLATE "C"))
 ORDER BY received_at DESC,id COLLATE "C" DESC LIMIT $4`, kind, cursor.ID, cursor.Submitted, issueReportPageSize+1)
	if err != nil {
		return err
	}
	reports, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (issueReportRow, error) {
		var result issueReportRow
		var address string
		if err := row.Scan(&result.ID, &result.Received, &result.Category, &address); err != nil {
			return result, err
		}
		if kind == problemReport {
			result.Host = address
			return result, nil
		}
		source, err := url.Parse(address)
		if err == nil {
			result.Host = source.Host
		}
		return result, err
	})
	if err != nil {
		return err
	}
	if len(reports) > issueReportPageSize {
		reports = reports[:issueReportPageSize]
		last := reports[len(reports)-1]
		page.Next = encodeTriageCursor(projectRequest{ID: last.ID, Submitted: last.Received})
	}
	page.Reports = reports
	if after != "" {
		page.LanguageURL += "&after=" + after
	}
	return nil
}

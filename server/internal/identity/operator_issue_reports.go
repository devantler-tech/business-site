package identity

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5"
)

const hostingNoticeViewAction = "hosting-reports.view"
const issueReportViewAction = "issue-reports.view"
const issueReportPageSize = 30

type issueReportRow struct {
	ID, Host, Location, Reason, Name, Email string
	Category                                reportCategory
	Received                                time.Time
}

func (r issueReportRow) Date() string { return r.Received.In(copenhagen).Format("2006-01-02 15:04") }

type operatorIssueReportsPage struct {
	pageData
	Reports   []issueReportRow
	Report    *issueReportRow
	Next      string
	IsProblem bool
}

func (b *browser) operatorIssueReports(w http.ResponseWriter, r *http.Request) {
	kind, action := hostingReport, hostingNoticeViewAction
	if r.URL.Path == issueReportInbox {
		kind, action = problemReport, issueReportViewAction
	}
	status, body := b.operatorCall(r, action, func(ctx context.Context, workspace string) ([]byte, error) {
		if humanOperatorAuthority(ctx) == nil {
			return nil, ErrDenied
		}
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(query["report"]) > 1 || len(query["after"]) > 1 {
			return nil, errOperatorInput
		}
		page := operatorIssueReportsPage{pageData: b.operatorData(r, "operator-issue-reports", workspace), IsProblem: kind == problemReport}
		if id := query.Get("report"); id != "" {
			if query.Has("after") || !opaqueRequestID.MatchString(id) {
				return nil, errOperatorInput
			}
			setOperatorTarget(ctx, id)
			var report issueReportRow
			err := b.foundation.pool.QueryRow(ctx, `SELECT id,received_at,category,location,reason,reporter_name,reporter_email
 FROM portal_issue_reports WHERE kind=$1 AND id=$2`, kind, id).
				Scan(&report.ID, &report.Received, &report.Category, &report.Location, &report.Reason, &report.Name, &report.Email)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, errOperatorInput
			}
			if err != nil {
				return nil, err
			}
			page.Report = &report
			page.LanguageURL += "&report=" + id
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

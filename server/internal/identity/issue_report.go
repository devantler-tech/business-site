package identity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
	"github.com/justinas/nosurf"
	"github.com/open-feature/go-sdk/openfeature"
)

const hostingNoticePath = "/portal/hosting/report"
const hostingNoticeInbox = "/portal/operator/hosting-reports"
const issueReportPath = "/portal/report-a-problem"
const issueReportInbox = "/portal/operator/reports"

type reportKind string

const (
	problemReport reportKind = "problem"
	hostingReport reportKind = "hosting"
)

func (k reportKind) path() string {
	if k == problemReport {
		return issueReportPath
	}
	return hostingNoticePath
}

var errIssueReportConflict = errors.New("hosting notice submission key already used")
var errIssueReportBusy = errors.New("hosting notice intake reached its current limit")

type issueReportForm struct {
	Key, Lang, Category, Location, Reason, Name, Email string
	Invalid                                            issueReportFieldErrors `json:"-"`
}

type issueReportFieldErrors struct {
	Reason, Location, Email bool
}

// EmailErrors says how to correct the reply address. A hosting notice can leave it out
// only when it reports child sexual abuse.
func (p issueReportPage) EmailErrors() []contactFieldError {
	email := p.Form.Email
	if email == "" {
		email = "?" // The typed text could not be shown again.
	}
	if !p.IsProblem && p.Form.Category != "child-safety" {
		correction, _ := emailCorrection("hosting-notice-email", email)
		return []contactFieldError{correction}
	}
	return optionalEmailErrors("issue-report-email", email)
}

type issueReportPage struct {
	pageData
	Form             issueReportForm
	Problem, Receipt string
	IsProblem        bool
	EmailOnly        bool
}

func (issueReportPage) ProblemCategories() [3]reportCategory {
	return [3]reportCategory{"other", "display", "sign-in"}
}

type reportCategory string

func (category reportCategory) Label(lang string, problem bool) string {
	var english, danish string
	switch category {
	case "display":
		english, danish = "Layout or display", "Visning eller layout"
	case "sign-in":
		english, danish = "Sign-in or access", "Login eller adgang"
	case "child-safety":
		english, danish = "Child sexual abuse or exploitation", "Seksuelle overgreb mod eller seksuel udnyttelse af børn"
	default:
		if problem {
			english, danish = "Other problem", "Andet problem"
		} else {
			english, danish = "Other illegal content", "Andet ulovligt indhold"
		}
	}
	if lang == "da" {
		return danish
	}
	return english
}

func (s *Foundation) hostingNoticesReady(ctx context.Context) bool {
	if !s.ready(ctx) {
		return false
	}
	enabled, err := s.flags.BooleanValue(ctx, "portal-hosting-notices", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled && s.flags.State() == openfeature.ReadyState
}

func (s *Foundation) issueReportsReady(ctx context.Context) bool {
	if !s.ready(ctx) {
		return false
	}
	enabled, err := s.flags.BooleanValue(ctx, "portal-issue-reports", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled && s.flags.State() == openfeature.ReadyState
}

func (b *browser) issueReportPageHandler(w http.ResponseWriter, r *http.Request) {
	kind, ready := b.publicReportRoute(r)
	if kind == hostingReport && !ready(r.Context()) {
		http.NotFound(w, r)
		return
	}
	b.renderIssueReport(w, r, kind, http.StatusOK, issueReportForm{Key: secret(), Lang: language(r), Category: "other"}, "")
}

func (b *browser) submitIssueReport(w http.ResponseWriter, r *http.Request) {
	kind, ready := b.publicReportRoute(r)
	if !ready(r.Context()) {
		http.NotFound(w, r)
		return
	}
	form, ok := readIssueReportForm(r, kind)
	if !ok {
		b.renderIssueReport(w, r, kind, http.StatusBadRequest, form, "")
		return
	}
	switch err := b.foundation.storeIssueReport(r.Context(), kind, form, ready); {
	case err == nil:
		b.renderIssueReport(w, r, kind, http.StatusCreated, form, form.Key)
	case errors.Is(err, ErrDenied):
		http.NotFound(w, r)
	case errors.Is(err, errIssueReportConflict):
		form.Key = secret()
		b.renderIssueReport(w, r, kind, http.StatusConflict, form, "")
	case errors.Is(err, errIssueReportBusy):
		w.Header().Set("Retry-After", "60")
		b.renderIssueReport(w, r, kind, http.StatusTooManyRequests, form, "")
	default:
		b.renderIssueReport(w, r, kind, http.StatusServiceUnavailable, form, "")
	}
}

func (b *browser) publicReportRoute(r *http.Request) (reportKind, func(context.Context) bool) {
	if r.URL.Path == issueReportPath {
		return problemReport, b.foundation.issueReportsReady
	}
	return hostingReport, b.foundation.hostingNoticesReady
}

func readIssueReportForm(r *http.Request, kind reportKind) (issueReportForm, bool) {
	form := issueReportForm{Key: secret(), Lang: language(r), Category: "other"}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") || r.ParseForm() != nil {
		return form, false
	}
	for name, values := range r.PostForm {
		if len(values) != 1 {
			return form, false
		}
		switch name {
		case "submission_key", "lang", "category", "location", "reason", "reporter_name", "reporter_email", "confirmed", "csrf_token":
		default:
			return form, false
		}
	}
	data := r.PostForm
	if lang := data.Get("lang"); lang != "en" && lang != "da" {
		return form, false
	}
	form.Lang = data.Get("lang")
	category := data.Get("category")
	if !kind.validCategory(category) {
		return form, false
	}
	form.Category = category
	location := strings.TrimSpace(data.Get("location"))
	reason := strings.TrimSpace(data.Get("reason"))
	name := strings.TrimSpace(data.Get("reporter_name"))
	email := mail.ReadableAddress(strings.TrimSpace(data.Get("reporter_email")))
	locationLimit := 2048
	if kind == problemReport {
		locationLimit = 160
	}
	if contactText(location, locationLimit, true) {
		form.Location = location
	}
	if utf8.RuneCountInString(reason) <= 2000 && contactText(strings.NewReplacer("\r", "", "\n", "").Replace(reason), 2000, true) {
		form.Reason = reason
	}
	if contactText(name, 120, false) {
		form.Name = name
	}
	if email == "" || contactEmail(email) {
		form.Email = email
	}
	invalid := issueReportFieldErrors{
		Reason:   form.Reason == "",
		Location: form.Location != location,
		Email:    form.Email != email,
	}
	if !opaqueRequestID.MatchString(data.Get("submission_key")) || invalid.Location ||
		invalid.Reason || form.Name != name || invalid.Email {
		if kind == problemReport {
			form.Invalid = invalid
		}
		if invalid.Email {
			form.Invalid.Email = true
			if contactText(email, 254, true) {
				form.Email = email
			}
		}
		return form, false
	}
	form.Key = data.Get("submission_key")
	if kind == problemReport {
		return form, name == "" && data.Get("confirmed") == ""
	}
	address, err := url.ParseRequestURI(form.Location)
	if data.Get("confirmed") != "yes" || err != nil || (address.Scheme != "https" && address.Scheme != "http") || address.Hostname() == "" || address.User != nil {
		return form, false
	}
	return form, category == "child-safety" || (name != "" && email != "")
}

func (k reportKind) validCategory(category string) bool {
	if k == problemReport {
		return category == "display" || category == "sign-in" || category == "other"
	}
	return category == "other" || category == "child-safety"
}

func (s *Foundation) storeIssueReport(ctx context.Context, kind reportKind, form issueReportForm, ready func(context.Context) bool) error {
	canonical, err := json.Marshal(form)
	if err != nil {
		return err
	}
	inputHash := digest(string(canonical))
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Serialize receipt creation to enforce one database-wide ceiling on this
	// signed-out route. Retrying a saved notice does not spend the allowance.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(1869820534, CASE WHEN $1='problem' THEN 1 ELSE 2 END)`, kind); err != nil {
		return err
	}
	var prior []byte
	var priorKind reportKind
	err = tx.QueryRow(ctx, `SELECT kind,input_hash FROM portal_issue_reports WHERE id=$1`, form.Key).Scan(&priorKind, &prior)
	switch {
	case err == nil:
		if priorKind != kind || !bytes.Equal(prior, inputHash) {
			return errIssueReportConflict
		}
	case errors.Is(err, pgx.ErrNoRows):
		inserted, err := tx.Exec(ctx, `INSERT INTO portal_issue_reports(id,kind,locale,category,location,reason,reporter_name,reporter_email,input_hash)
 SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9
 WHERE (SELECT count(*) FROM portal_issue_reports WHERE kind=$2 AND received_at>statement_timestamp()-interval '1 minute')<24
 ON CONFLICT (id) DO NOTHING`, form.Key, kind, form.Lang, form.Category, form.Location, form.Reason, form.Name, form.Email, inputHash)
		if err != nil {
			return err
		}
		if inserted.RowsAffected() != 1 {
			return errIssueReportBusy
		}
		if kind == hostingReport && form.Email != "" {
			if _, err := tx.Exec(ctx, `INSERT INTO portal_hosting_notice_receipts(report_id) VALUES($1)`, form.Key); err != nil {
				return err
			}
		}
	default:
		return err
	}
	if !ready(ctx) {
		return ErrDenied
	}
	return tx.Commit(ctx)
}

func (b *browser) renderIssueReport(w http.ResponseWriter, r *http.Request, kind reportKind, status int, form issueReportForm, receipt string) {
	page := issueReportPage{pageData: b.data(r, "hosting-notice", "", nosurf.Token(r)), Receipt: receipt, IsProblem: kind == problemReport}
	page.EmailOnly = page.IsProblem && !page.IssueReportsEnabled
	page.Lang = form.Lang
	page.LanguageURL = b.visible(kind.path()) + "?lang=da"
	page.Title = "Report illegal content"
	if page.Lang == "da" {
		page.LanguageURL = b.visible(kind.path()) + "?lang=en"
		page.Title = "Indberet ulovligt indhold"
	}
	if page.IsProblem {
		page.Title = "Report a problem"
		if page.Lang == "da" {
			page.Title = "Meld et problem"
		}
	}
	if receipt != "" {
		page.Title = "Report received"
		if page.Lang == "da" {
			page.Title = "Indberetning modtaget"
		}
	} else {
		page.Form = form
	}
	switch status {
	case http.StatusBadRequest:
		page.Problem = "invalid"
	case http.StatusConflict:
		page.Problem = "conflict"
	case http.StatusTooManyRequests, http.StatusServiceUnavailable:
		page.Problem = "unavailable"
	}
	b.writePage(w, status, "issue-report.html", page)
}

// writePage answers with a complete page, or with an error when it can't be made.
func (b *browser) writePage(w http.ResponseWriter, status int, name string, page any) {
	var out bytes.Buffer
	if err := b.templates().ExecuteTemplate(&out, name, page); err != nil {
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(out.Bytes())
}

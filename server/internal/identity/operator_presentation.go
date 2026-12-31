package identity

import (
	"bytes"
	"net/http"

	"github.com/justinas/nosurf"
)

func (b *browser) renderOperator(w http.ResponseWriter, r *http.Request, client string) {
	page := b.operatorData(r, "operator", client)
	var body bytes.Buffer
	if err := b.operatorOverview(r, &page, &body); err != nil {
		b.triageError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body.Bytes())
}

// writeOperatorActionPage releases the complete response of an audited action.
// Callers select the statuses their native routes expose.
func (b *browser) writeOperatorActionPage(w http.ResponseWriter, r *http.Request, status int, result []byte) {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		switch status {
		case http.StatusUnauthorized:
			b.render(w, r, status, "operator-sign-in-required", "", "")
			return
		case http.StatusForbidden:
			b.render(w, r, status, "operator-access-denied", "", "")
			return
		}
	}
	if status != http.StatusOK && (status != http.StatusServiceUnavailable || len(result) == 0) {
		b.render(w, r, status, "operator-action-error", "", "")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(result)
}

// operatorData is presentation after the caller has established operator
// authority. Existing operator handlers keep their final authorization checks.
func (b *browser) operatorData(r *http.Request, kind, client string) pageData {
	d := b.data(r, kind, client, nosurf.Token(r))
	if kind == "triage" && r.Method == http.MethodPost {
		// Changing language must never replay a project action.
		d.LanguageURL = b.visible(operatorRequestInbox) + "?lang=" + d.Words("da", "en")
	}
	if kind == "operator" && b.foundation.companyWorkspaceReady(r.Context()) && b.foundation.companyOperatorAllowed(b.principal(r.Context())) {
		_ = b.foundation.pool.QueryRow(r.Context(), "SELECT EXISTS (SELECT 1 FROM portal_workspaces WHERE id=$1)", operatorWorkspace).Scan(&d.CompanyAvailable)
	}
	d.OperatorMenu = true
	d.CalendarConflictsEnabled = b.foundation.calendarConflictReviewReady(r.Context())
	d.Intro = ""
	if kind != "operator" {
		d.TriageEnabled = b.foundation.triageReady(r.Context())
	}
	switch kind {
	case "operator":
		d.Title = "Overview"
		if d.Lang == "da" {
			d.Title = "Oversigt"
		}
	case "operator-customers":
		d.Title = "Workspaces"
		if d.Lang == "da" {
			d.Title = "Arbejdsområder"
		}
	case "operator-customer-accounts":
		d.Title = "Customers"
		if d.Lang == "da" {
			d.Title = "Kunder"
		}
	case "operator-invite":
		d.Title = "Invite a customer"
		if d.Lang == "da" {
			d.Title = "Inviter en kunde"
		}
	case "operator-audit":
		d.Title, d.Intro = "Audit log", "See recent actions by operators and agents."
		if d.Lang == "da" {
			d.Title, d.Intro = "Revisionslog", "Se de seneste handlinger fra operatører og agenter."
		}
	case "operator-calendar-conflicts":
		d.Title = "Calendar review"
		if d.Lang == "da" {
			d.Title = "Kalenderstatus"
		}
	case "operator-issue-reports":
		d.Title = "Issue reports"
		if d.Lang == "da" {
			d.Title = "Indberetninger"
		}
	default:
		d.Title = "Operator workspace"
		if d.Lang == "da" {
			d.Title = "Operatørportal"
		}
	}
	return d
}

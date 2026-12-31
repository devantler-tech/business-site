package identity

// cspell:words arbejder projekter genåbnet

import (
	"bytes"
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

type projectAction struct {
	ID, Name, Result string
}

func (a projectAction) Message(lang string) string {
	switch a.Result {
	case "closed":
		return auditLabel(lang, "Project closed.", "Projektet er lukket.")
	case "reopened":
		return auditLabel(lang, "Project reopened.", "Projektet er genåbnet.")
	case "hosting":
		return auditLabel(lang, "Choose the last month of hosting first.", "Vælg først den sidste måned med hosting.")
	case "payment":
		return auditLabel(lang, "Check the open payment first.", "Tjek først den åbne betaling.")
	case "agent":
		return auditLabel(lang, "An agent is still working on the project.", "En agent arbejder stadig på projektet.")
	case "work":
		return auditLabel(lang, "Finish the work on the project first.", "Gør først arbejdet på projektet færdigt.")
	case "cancelled":
		return auditLabel(lang, "The customer cancelled this request.", "Kunden har annulleret forespørgslen.")
	default:
		return auditLabel(lang, "Check the project again. Nothing changed.", "Tjek projektet igen. Intet blev ændret.")
	}
}

func (a projectAction) Link(lang string) string {
	path := "/operator/requests/" + a.ID + "?lang=" + lang
	switch a.Result {
	case "hosting":
		return path + "&end=hosting"
	case "payment":
		return path + "#order-heading"
	case "work":
		return path + "#project"
	case "agent":
		return path + "#agent-history"
	}
	return path
}

func (b *browser) loadProjectActions(ctx context.Context, p Principal, page *triagePageData) error {
	row := page.Requests[0]
	if row.ProjectOrder != "" || p.viewer != nil {
		return nil
	}
	a := projectAction{ID: row.ID, Name: row.Title}
	if row.ByCustomer {
		a.Result = "cancelled"
	} else if row.InboxClosed() {
		a.Result = "reopen"
	} else if err := b.foundation.pool.QueryRow(ctx, "SELECT public.portal_project_close_reason($1)", row.ID).Scan(&a.Result); err != nil {
		return errTriageStorage
	}
	page.ProjectAction = &a
	if row.InboxClosed() {
		items, _, err := b.inspectProjects(ctx, b.foundation.pool, p, []string{row.ID}, "")
		if err != nil || len(items) != 1 {
			return errTriageStorage
		}
		page.Deletion = &items[0]
	}
	if page.Order != nil && page.Order.End != nil && page.Order.Withdrawn == nil {
		last := page.Order.End.LastMonth
		day := time.Date(last.Year(), last.Month()+1, 0, 0, 0, 0, 0, time.UTC)
		page.LastHostingDay = day.Format("2 January 2006")
		if page.Lang == "da" {
			page.LastHostingDay = day.Format("2. ") + paceMonthLabel(day, "da")
		}
	}
	return b.foundation.triageOperator(ctx, p)
}

// projectDecision reads what a signed-in operator chose to do with the selected projects.
func (b *browser) projectDecision(ctx context.Context, r *http.Request, actions ...string) (*operatorAuthority, []string, string, error) {
	actor := humanOperatorAuthority(ctx)
	if actor == nil || actor.principal.viewer != nil || !b.foundation.triageReady(ctx) {
		return nil, nil, "", ErrDenied
	}
	ids, action, ok := projectSelection(r)
	if !ok || !slices.Contains(actions, action) {
		return nil, nil, "", errOperatorInput
	}
	return actor, ids, action, nil
}

// The list and the detail form use the same action. One transaction per
// project lets a later refusal leave earlier results intact.
func (b *browser) archiveProjects(w http.ResponseWriter, r *http.Request) {
	status, result := b.operatorCall(r, "projects.archive", func(ctx context.Context, client string) ([]byte, error) {
		actor, ids, action, err := b.projectDecision(ctx, r, "close", "reopen")
		if err != nil {
			return nil, err
		}
		page := triagePageData{pageData: b.operatorData(r, "triage", client)}
		page.Title = page.Words("Project results", "Resultat for projekter")
		for _, id := range ids {
			a, err := b.archiveProject(ctx, actor.principal, id, action == "reopen")
			if err != nil {
				return nil, err
			}
			page.Results = append(page.Results, a)
		}
		var out bytes.Buffer
		err = b.templates().ExecuteTemplate(&out, "triage.html", page)
		return out.Bytes(), err
	})
	b.writeOperatorActionPage(w, r, status, result)
}

func projectSelection(r *http.Request) ([]string, string, bool) {
	if r.ParseForm() != nil {
		return nil, "", false
	}
	for name, values := range r.PostForm {
		if name == "confirm" && r.PostForm.Get("action") == "delete" && len(values) == 1 {
			continue
		}
		if name != "project" && (len(values) != 1 || !slices.Contains([]string{"lang", "csrf_token", "action"}, name)) {
			return nil, "", false
		}
	}
	ids := r.PostForm["project"]
	if len(ids) < 1 || len(ids) > triagePageSize {
		return nil, "", false
	}
	for index, id := range ids {
		if !opaqueRequestID.MatchString(id) || slices.Contains(ids[:index], id) {
			return nil, "", false
		}
	}
	return ids, r.PostForm.Get("action"), true
}

func (b *browser) archiveProject(ctx context.Context, p Principal, id string, reopen bool) (projectAction, error) {
	a := projectAction{ID: id}
	tx, err := b.foundation.pool.Begin(ctx)
	if err != nil {
		return a, err
	}
	defer rollbackProposalWrite(ctx, tx)
	if !b.operatorMutationAllowed(ctx, tx) || !b.foundation.triageReady(ctx) {
		return a, ErrDenied
	}
	if err = lockProposalRequest(ctx, tx, id); err != nil {
		return a, err
	}
	err = tx.QueryRow(ctx, `SELECT `+requestDisplayTitle+`,public.portal_archive_project(q.id,$2,$3,$4::uuid,$5)
 FROM portal_requests q`+requestLatestRevision+requestApplicationDetails+`
 WHERE q.id=$1 AND q.project_order_id IS NULL`, id, p.issuer, p.subject, p.membershipIncarnation, reopen).Scan(&a.Name, &a.Result)
	if err == pgx.ErrNoRows {
		a.Name, a.Result = id, "missing"
		return a, nil
	}
	if err != nil {
		return a, err
	}
	if !b.foundation.triageReady(ctx) || !b.operatorMutationAllowed(ctx, tx) {
		return a, ErrDenied
	}
	return a, tx.Commit(ctx)
}

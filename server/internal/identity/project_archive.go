package identity

// cspell:words arbejder projekter genåbnet slettet kodelager Ophæv testtilstand bekræftede testabonnementet stoppet

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

type projectAction struct {
	ID, Name, Result string
	CanDecline       bool   // it waits for an offer, and the customer can be emailed
	Mail             string // how the email about declining it went, or empty
	testRemains      bool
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
	case "shared":
		return auditLabel(lang, "Another customer uses the same code. Correct the project's repository first.", "En anden kunde bruger den samme kode. Ret først projektets kodelager.")
	case "paused":
		return auditLabel(lang, "Lift the customer's pause first.", "Ophæv først kundens pause.")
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
	case "agent", "work", "shared":
		return path + "#project"
	case "paused":
		return path + "#work-pause"
	}
	return path
}

// projectDone is what the operator just did. It follows them back to the page they came from.
type projectDone struct {
	Action     string
	Count      int
	TestRemain bool
}

func readProjectDone(q url.Values) projectDone {
	count, err := strconv.Atoi(q.Get("count"))
	if err != nil || count < 1 || count > triagePageSize || !slices.Contains([]string{"closed", "reopened", "deleted"}, q.Get("done")) {
		return projectDone{}
	}
	return projectDone{Action: q.Get("done"), Count: count, TestRemain: q.Get("test") == "remains"}
}

func (d projectDone) Message(lang string) string {
	texts := map[string][4]string{
		"closed":   {"Project closed.", "Projektet er lukket.", "%d projects closed.", "%d projekter er lukket."},
		"reopened": {"Project reopened.", "Projektet er genåbnet.", "%d projects reopened.", "%d projekter er genåbnet."},
		"deleted":  {"Project deleted.", "Projektet er slettet.", "%d projects deleted.", "%d projekter er slettet."},
	}[d.Action]
	message := auditLabel(lang, texts[0], texts[1])
	if d.Count > 1 {
		message = fmt.Sprintf(auditLabel(lang, texts[2], texts[3]), d.Count)
	}
	if d.TestRemain {
		message += " " + auditLabel(lang, "Stripe's test mode did not confirm that the test subscription ended.", "Stripes testtilstand bekræftede ikke, at testabonnementet er stoppet.")
	}
	return message
}

// projectReturn leads back to the list or the project the form was on, with its filters.
func projectReturn(r *http.Request, done projectDone, ids ...string) (string, bool) {
	form := r.PostForm
	filter := triageListQuery{Search: form.Get("inbox_search"), OfferFilter: form.Get("inbox_offer"), Cursor: form.Get("inbox_cursor"), ClosedOnly: form.Get("state") == "closed"}
	if _, valid := filter.validate(); !valid {
		return "", false
	}
	path := operatorRequestInbox
	if form.Get("view") == "project" && done.Action != "deleted" {
		path += "/" + ids[0]
	} else if form.Get("view") == "project" {
		// The project is gone, so its list is the closest place left.
		filter = triageListQuery{ClosedOnly: true}
	}
	target := filter.url(path, language(r))
	if done.Action == "" {
		return target + "&" + url.Values{"delete": ids, "name": {"different"}}.Encode(), true
	}
	target += fmt.Sprintf("&done=%s&count=%d", done.Action, done.Count)
	if done.TestRemain {
		target += "&test=remains"
	}
	return target, true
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
	a.CanDecline = a.Result == "" && page.Customer != nil && b.foundation.sender() != nil
	if a.Result == "reopen" {
		var err error
		if a.Mail, err = readProgressMailState(ctx, b.foundation.pool, row.ID, declineMailEvent); err != nil {
			return err
		}
	}
	page.ProjectAction = &a
	if row.InboxClosed() {
		items, fingerprint, err := b.inspectProjects(ctx, b.foundation.pool, p, []string{row.ID}, "")
		if err != nil {
			return errTriageStorage
		}
		if len(items) == 0 {
			return pgx.ErrNoRows
		}
		page.Deletion = &items[0]
		if slices.Contains(page.DeleteProjects, row.ID) {
			page.reviewDeletion(items, fingerprint, b.foundation.customerDeletionJournal == nil)
		}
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
// project lets a later refusal leave earlier results intact. The operator
// returns to the same page unless a project was refused and needs a reason.
func (b *browser) archiveProjects(w http.ResponseWriter, r *http.Request) {
	target := ""
	status, result := b.operatorCall(r, "projects.archive", func(ctx context.Context, client string) ([]byte, error) {
		actor, ids, action, err := b.projectDecision(ctx, r, "close", "reopen", "decline")
		if err == nil && action == "decline" && r.PostForm.Get("view") != "project" {
			err = errOperatorInput
		}
		if err != nil {
			return nil, err
		}
		page := triagePageData{pageData: b.operatorData(r, "triage", client)}
		page.Title = page.Words("Project results", "Resultat for projekter")
		done := projectDone{}
		for _, id := range ids {
			a, err := b.archiveProject(ctx, actor.principal, id, action)
			if err != nil {
				return nil, err
			}
			page.Results = append(page.Results, a)
			if a.Result == "closed" || a.Result == "reopened" {
				done.Action = a.Result
				done.Count++
				done.TestRemain = done.TestRemain || a.testRemains
			}
		}
		if done.Count == len(ids) {
			var valid bool
			if target, valid = projectReturn(r, done, ids...); !valid {
				return nil, errOperatorInput
			}
			return nil, nil
		}
		var out bytes.Buffer
		err = b.templates().ExecuteTemplate(&out, "triage.html", page)
		return out.Bytes(), err
	})
	b.writeProjectAction(w, r, status, result, target)
}

func (b *browser) writeProjectAction(w http.ResponseWriter, r *http.Request, status int, result []byte, target string) {
	if status == http.StatusOK && target != "" {
		http.Redirect(w, r, target, http.StatusSeeOther)
		return
	}
	b.writeOperatorActionPage(w, r, status, result)
}

func projectSelection(r *http.Request) ([]string, string, bool) {
	if r.ParseForm() != nil {
		return nil, "", false
	}
	for name, values := range r.PostForm {
		if (name == "confirm" || name == "name") && r.PostForm.Get("action") == "delete" && len(values) == 1 {
			continue
		}
		if name != "project" && (len(values) != 1 || !slices.Contains([]string{"lang", "csrf_token", "action", "state", "view", "inbox_search", "inbox_offer", "inbox_cursor"}, name)) {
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
	return ids, r.PostForm.Get("action"), r.PostForm.Get("view") != "project" || len(ids) == 1
}

// declineReady reports whether a project can be declined with an email to the customer.
func (s *Foundation) declineReady(ctx context.Context) bool {
	return s.sender() != nil && s.declineMailReady(ctx)
}

func (b *browser) archiveProject(ctx context.Context, p Principal, id, action string) (projectAction, error) {
	a := projectAction{ID: id}
	reopen, decline := action == "reopen", action == "decline"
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
	if a.Result == "reopened" {
		if err = b.foundation.cancelDeclineMail(ctx, tx, id); err != nil {
			return a, err
		}
	}
	if decline && a.Result == "closed" {
		if err = b.declineProject(ctx, tx, id); err != nil {
			return a, err
		}
	}
	order := ""
	if a.Result == "closed" {
		if order, err = b.foundation.endTestOrder(ctx, tx, p, id); err != nil {
			return a, err
		}
	}
	if !b.foundation.triageReady(ctx) || order != "" && !b.foundation.internalOrderingReady(ctx) || !b.operatorMutationAllowed(ctx, tx) {
		return a, ErrDenied
	}
	if err = tx.Commit(ctx); err != nil {
		return a, err
	}
	if order != "" && b.foundation.endCompanyCheckouts(ctx, order) != nil {
		// Only Stripe's test mode is behind. The project is closed either way.
		a.testRemains = true
	}
	return a, nil
}

// declineProject tells the customer that we don't take the project. Closing it held the same
// lock as an order and a shared offer, so neither can come between.
func (b *browser) declineProject(ctx context.Context, tx pgx.Tx, id string) error {
	var waits bool
	if err := tx.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM portal_orders WHERE request_id=$1)
 AND NOT EXISTS (SELECT 1 FROM (SELECT * FROM portal_proposal_visibility WHERE request_id=$1 ORDER BY event DESC LIMIT 1) v
  WHERE v.action='share' AND NOT EXISTS (SELECT 1 FROM portal_proposal_declines d WHERE (d.request_id,d.visibility_event)=(v.request_id,v.event)))
 AND NOT EXISTS (SELECT 1 FROM portal_internal_funding_workspaces i JOIN portal_requests q ON q.client_id=i.workspace_id WHERE q.id=$1)`, id).Scan(&waits); err != nil {
		return errTriageStorage
	}
	if !waits || !b.foundation.declineReady(ctx) {
		return errOperatorInput
	}
	return b.foundation.queueDeclineMail(ctx, tx, id)
}

// endTestOrder stops the hosting of a closed company test order. Nobody pays for one, so it needs
// no notice and sends no email. It returns the order whose test subscription then has to end.
func (s *Foundation) endTestOrder(ctx context.Context, tx pgx.Tx, p Principal, id string) (string, error) {
	var order string
	err := tx.QueryRow(ctx, `SELECT id FROM portal_orders WHERE request_id=$1 AND company_test_checkout`, id).Scan(&order)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", errTriageStorage
	}
	if !s.internalOrderingReady(ctx) {
		return "", ErrDenied
	}
	last := s.clientLastBilledMonth(projectOrder{CompanyTestCheckout: true})
	if _, err = tx.Exec(ctx, `INSERT INTO portal_order_ends(order_id,last_month,source,operator_issuer,operator_subject)
 SELECT o.id,$2,'operator',$3,$4 FROM portal_orders o WHERE o.id=$1 AND o.monthly_minor>0
 AND NOT EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=o.id) ON CONFLICT(order_id) DO NOTHING`, order, last, p.issuer, p.subject); err != nil {
		return "", errTriageStorage
	}
	return order, nil
}

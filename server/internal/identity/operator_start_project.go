package identity

// cspell:words projekt

import (
	"context"
	"net/http"
	"net/url"

	"github.com/jackc/pgx/v5"
)

const (
	startProjectAction = "projects.start"
	startProjectPath   = "/portal/operator/customers/projects"
	startProjectView   = "start-project"
)

// openProjectForm shows the operator the form that startProject reads.
func (b *browser) openProjectForm(ctx context.Context, page *managementPage) error {
	if !page.Detail.Manageable || !b.foundation.requestsReady(ctx) {
		return errOperatorInput
	}
	page.Title, page.Intro = "Start a project", page.Detail.Name
	if page.Lang == "da" {
		page.Title = "Start et projekt"
	}
	page.ProjectKey = secret()
	page.LanguageURL += "&workspace=" + url.QueryEscape(page.Detail.ID) + "&view=" + startProjectView
	return nil
}

// startProject starts a project in a customer's workspace, so the operator can send an
// offer before the customer has asked for one (#1884). It becomes an ordinary request:
// the customer answers, orders, edits and cancels it as if they had sent it. The
// company's own workspace already files its projects through the customer's own form.
func (b *browser) startProject(ctx context.Context, r *http.Request) (any, error) {
	s := b.foundation
	d, problems := parseProjectRequestFields(r, false, "workspace", "customer_language")
	workspace := r.PostForm.Get("workspace")
	d.lang = r.PostForm.Get("customer_language")
	if problems != (requestInputErrors{}) || d.ProjectOrder != "" || !validCustomerWorkspace(workspace) ||
		d.lang != "da" && d.lang != "en" {
		return nil, errOperatorInput
	}
	d.StartedByOperator = true
	return b.changeWorkspace(ctx, workspace, func(tx pgx.Tx, _ string, closed bool) (any, error) {
		if closed {
			return nil, errOperatorInput
		}
		if err := s.checkRequestInProgress(ctx, tx, workspace, d.Key); err != nil {
			return nil, err
		}
		saved, err := saveRequest(ctx, tx, workspace, d)
		if err != nil {
			return nil, err
		}
		setOperatorTarget(ctx, saved.ID)
		return map[string]string{"id": saved.ID}, nil
	})
}

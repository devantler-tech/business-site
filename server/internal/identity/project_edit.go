package identity

import (
	"bytes"
	"context"
	_ "embed"
	"net/http"
	"strings"
)

//go:embed project-edit.sql
var projectEditSchema string

const editCalls = "public.portal_edit_project(text,text,text,uuid,integer,integer,integer,text,text,text,text,text[],text)," +
	"public.portal_edit_workspace(text,text,uuid,text,text,text,bigint,text,text,text)"

func editMigration() string { return projectEditSchema + workspaceEditSchema }

// Pick an active customer, then use the same project form as their own page.
func (b *browser) newOperatorProject(w http.ResponseWriter, r *http.Request) {
	status, result := b.operatorCall(r, "projects.new", func(ctx context.Context, client string) ([]byte, error) {
		if actor := humanOperatorAuthority(ctx); actor == nil || actor.principal.viewer != nil {
			return nil, ErrDenied
		}
		spaces, err := b.workspaces(ctx)
		if err != nil {
			return nil, err
		}
		page := triagePageData{pageData: b.operatorData(r, "triage", client), NewProject: true}
		page.Title = page.Words("New project", "Nyt projekt")
		for _, space := range spaces {
			if space.Manageable {
				page.ProjectCustomers = append(page.ProjectCustomers, space)
			}
		}
		var out bytes.Buffer
		err = b.templates().ExecuteTemplate(&out, "triage.html", page)
		return out.Bytes(), err
	})
	b.writeOperatorActionPage(w, r, status, result)
}

func (b *browser) editOperatorProject(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	status, result := b.operatorCall(r, "projects.edit", func(ctx context.Context, _ string) ([]byte, error) {
		actor := humanOperatorAuthority(ctx)
		if actor == nil || actor.principal.viewer != nil {
			return nil, ErrDenied
		}
		var name, prior, brief, product, revision, version, offer, lang string
		if err := decodeOperatorInput(r, nil, map[string]*string{
			"title": &name, "brief": &brief, "product": &product, "revision": &revision,
			"title_version": &version, "expected_title": &prior, "offer_event": &offer, "lang": &lang,
		}); err != nil {
			return nil, err
		}
		seen, ok := proposalNumber(revision, 99999998)
		title, tok := proposalNumber(version, 99999998)
		event, eok := proposalNumber(offer, 100)
		if !opaqueRequestID.MatchString(id) || !ok || !tok || !eok ||
			requestTextIssue(name, 120, false) != "" || requestTextIssue(prior, 120, false) != "" {
			return nil, errOperatorInput
		}
		var description, kind any
		if r.PostForm.Has("brief") || r.PostForm.Has("product") {
			brief = strings.ReplaceAll(strings.ReplaceAll(brief, "\r\n", "\n"), "\r", "\n")
			if requestTextIssue(brief, 1200, true) != "" || !validRequestProduct(product) {
				return nil, errOperatorInput
			}
			description, kind = strings.TrimSpace(brief), product
		}
		setOperatorTarget(ctx, id)
		tx, err := b.foundation.pool.Begin(ctx)
		if err != nil {
			return nil, err
		}
		defer rollbackProposalWrite(ctx, tx)
		p := actor.principal
		var outcome string
		nonce := secret()
		var compatible []string
		for _, addon := range availableAddons(product, false) {
			compatible = append(compatible, addon.ID)
		}
		err = tx.QueryRow(ctx, "SELECT public.portal_edit_project($1,$2,$3,$4::uuid,$5,$6,$7,$8,$9,$10,$11,$12,$13)",
			id, p.issuer, p.subject, p.membershipIncarnation, seen, title, event, strings.TrimSpace(name), description, kind, nonce, compatible, prior).Scan(&outcome)
		if err != nil {
			return nil, err
		}
		switch outcome {
		case "saved", "unchanged":
		case "changed":
			return nil, errRequestConflict
		default:
			return nil, errOperatorInput
		}
		// Editing an open offer also withdraws it. That is sharing, which has a setting of its own.
		var withdrawn bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM portal_proposal_visibility
 WHERE request_id=$1 AND submission_key=$2)`, id, nonce).Scan(&withdrawn); err != nil {
			return nil, err
		}
		// The sharing check can wait. Revalidate the original session after it.
		if withdrawn && !b.foundation.sharingReady(ctx) || !b.operatorMutationAllowed(ctx, tx) {
			return nil, ErrDenied
		}
		return nil, tx.Commit(ctx)
	})
	switch status {
	case http.StatusOK:
		http.Redirect(w, r, b.visible("/portal/operator/requests/"+id+"?lang="+language(r)), http.StatusSeeOther)
	case http.StatusConflict, http.StatusBadRequest:
		b.render(w, r, status, "project-edit-error", "", "")
	default:
		b.writeOperatorActionPage(w, r, status, result)
	}
}

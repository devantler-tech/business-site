package identity

import (
	"context"
	_ "embed"
	"net/http"
	"strconv"
	"strings"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
)

//go:embed workspace_edit.sql
var workspaceEditSchema string

const editWorkspaceAction = "workspaces.edit"

// Keep the existing name-only API intact. A native edit also binds the
// workspace name and the revision of the contact the operator saw.
func (b *browser) editWorkspace(ctx context.Context, r *http.Request, actor *operatorAuthority) (any, error) {
	if actor.principal.viewer != nil {
		return nil, ErrDenied
	}
	var workspace, prior, name, revision, contact, email, invoice string
	fields := map[string]*string{
		"workspace": &workspace, "expected_name": &prior, "name": &name, "revision": &revision,
		"contact_name": &contact, "email": &email, "invoice_email": &invoice,
	}
	if decodeOperatorInput(r, nil, fields) != nil || !validCustomerWorkspace(workspace) || !validWorkspaceDisplayName(name) {
		return nil, errOperatorInput
	}
	for field := range fields {
		if !r.PostForm.Has(field) {
			return nil, errOperatorInput
		}
	}
	version, err := strconv.ParseInt(revision, 10, 64)
	if err != nil || version < 0 {
		return nil, errOperatorInput
	}
	contact = strings.TrimSpace(contact)
	email, invoice = mail.ReadableAddress(email), mail.ReadableAddress(strings.TrimSpace(invoice))
	if version != 0 || contact != "" || email != "" || invoice != "" {
		if !contactText(contact, 120, true) || !contactEmail(email) || invoice != "" && !contactEmail(invoice) {
			return nil, errOperatorInput
		}
	}
	return b.changeWorkspace(ctx, workspace, func(tx pgx.Tx, current string, closed bool) (any, error) {
		if closed || current != prior {
			return nil, errOperatorInput
		}
		if version > 0 {
			d := contactData{Email: email, InvoiceEmail: invoice, InvoiceGiven: true}
			if err := settleReturnedEmails(ctx, tx, workspace, d); err != nil {
				return nil, err
			}
		}
		var saved bool
		p := actor.principal
		err := tx.QueryRow(ctx, `SELECT public.portal_edit_workspace($1,$2,$3::uuid,$4,$5,$6,$7,$8,$9,$10)`,
			p.issuer, p.subject, p.membershipIncarnation, workspace, prior, name, version, contact, email, invoice).Scan(&saved)
		if err != nil {
			return nil, err
		}
		if !saved {
			return nil, errOperatorInput
		}
		return map[string]string{"id": workspace, "name": name}, nil
	})
}

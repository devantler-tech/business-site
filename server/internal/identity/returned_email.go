package identity

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

const recordReturnedEmailAction = "workspaces.returned-email.record"
const handleReturnedEmailAction = "workspaces.returned-email.handle"

const recordReturnedEmailPath = customerWorkspacePath + "/returned-email"
const handleReturnedEmailPath = recordReturnedEmailPath + "/handled"

var returnedEmailKinds = []string{"offer", "order", "invoice", "other"}

// returnedEmail is an email the customer's mail server sent back after accepting it.
type returnedEmail struct {
	Workspace, Name, Kind string
	On                    time.Time
}

// Day is the date as the forms send it.
func (e returnedEmail) Day() string { return e.On.Format(time.DateOnly) }

// returnedEmails lists what is not settled yet: for one workspace, or for every open one.
func (s *Foundation) returnedEmails(ctx context.Context, workspace string) ([]returnedEmail, error) {
	rows, err := s.pool.Query(ctx, `SELECT r.client_id,coalesce(w.display_name,r.client_id),r.kind,r.returned_on
 FROM portal_returned_emails r LEFT JOIN portal_workspace_settings w ON w.workspace_id=r.client_id
 WHERE CASE WHEN $1='' THEN w.closed_at IS NULL ELSE r.client_id=$1 END
 ORDER BY r.returned_on DESC,r.client_id COLLATE "C",r.kind`, workspace)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[returnedEmail])
}

// readReturnedEmails is the request list's read, for a current operator only.
func (s *Foundation) readReturnedEmails(ctx context.Context, p Principal) ([]returnedEmail, error) {
	if err := s.triageOperator(ctx, p); err != nil {
		return nil, err
	}
	result, err := s.returnedEmails(ctx, "")
	if err != nil {
		return nil, errTriageStorage
	}
	return result, s.triageOperator(ctx, p)
}

func (b *browser) loadReturnedEmails(ctx context.Context, page *managementPage) error {
	err := b.foundation.pool.QueryRow(ctx, `SELECT coalesce(max(email),''),coalesce(max(invoice_email),''),
 coalesce(max(name),''),coalesce(max(revision),0) FROM portal_contacts WHERE client_id=$1`,
		page.Detail.ID).Scan(&page.ContactEmail, &page.InvoiceEmail, &page.ContactName, &page.ContactRevision)
	if err != nil {
		return err
	}
	page.Today = time.Now().In(copenhagen).Format(time.DateOnly)
	page.ReturnedEmails, err = b.foundation.returnedEmails(ctx, page.Detail.ID)
	return err
}

func (b *browser) recordReturnedEmail(ctx context.Context, r *http.Request) (any, error) {
	return b.changeReturnedEmail(ctx, r, `INSERT INTO portal_returned_emails(client_id,kind,returned_on)
 VALUES($1,$2,$3::text::date) ON CONFLICT DO NOTHING`)
}

func (b *browser) handleReturnedEmail(ctx context.Context, r *http.Request) (any, error) {
	return b.changeReturnedEmail(ctx, r, `DELETE FROM portal_returned_emails
 WHERE client_id=$1 AND kind=$2 AND returned_on=$3::text::date`)
}

// changeReturnedEmail runs one of the two statements above. Repeating either changes nothing.
func (b *browser) changeReturnedEmail(ctx context.Context, r *http.Request, statement string) (any, error) {
	var workspace, kind, day string
	fields := map[string]*string{"workspace": &workspace, "kind": &kind, "day": &day}
	if err := decodeOperatorInput(r, nil, fields); err != nil || !validCustomerWorkspace(workspace) || !slices.Contains(returnedEmailKinds, kind) {
		return nil, errOperatorInput
	}
	on, err := time.Parse(time.DateOnly, day)
	if err != nil || on.Year() < 2000 || day > time.Now().In(copenhagen).Format(time.DateOnly) {
		return nil, errOperatorInput
	}
	return b.changeWorkspace(ctx, workspace, func(tx pgx.Tx, _ string, closed bool) (any, error) {
		var saved bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM portal_contacts WHERE client_id=$1)`, workspace).Scan(&saved); err != nil {
			return nil, err
		}
		if closed || !saved {
			return nil, errOperatorInput
		}
		_, err := tx.Exec(ctx, statement, workspace, kind, day)
		return map[string]bool{"saved": true}, err
	})
}

// settleReturnedEmails removes the notices about an address the customer is replacing. It runs
// before the contact is updated and in the same transaction. Invoices can have their own address.
func settleReturnedEmails(ctx context.Context, tx pgx.Tx, client string, d contactData) error {
	_, err := tx.Exec(ctx, `DELETE FROM portal_returned_emails r USING portal_contacts c
 WHERE r.client_id=$1 AND c.client_id=r.client_id AND CASE WHEN r.kind='invoice'
  THEN coalesce(nullif(c.invoice_email,''),c.email)<>coalesce(nullif(CASE WHEN $3::boolean THEN $4::text ELSE c.invoice_email END,''),$2::text)
  ELSE c.email<>$2::text END`, client, d.Email, d.InvoiceGiven, d.InvoiceEmail)
	return err
}

package identity

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

const linkBillingContactAction = "workspaces.billing-contact.link"

func (b *browser) loadWorkspaceBillingContact(ctx context.Context, page *managementPage) error {
	if _, ok := b.foundation.billingContactReader().(billingContactDirectory); !ok {
		return nil
	}
	page.BillingContactsAvailable = true
	return b.foundation.pool.QueryRow(ctx, `SELECT
 COALESCE((SELECT email FROM portal_contacts WHERE client_id=$1),''),
 EXISTS(SELECT 1 FROM portal_numina_contacts WHERE client_id=$1)`, page.Detail.ID).
		Scan(&page.BillingContactEmail, &page.BillingContactLinked)
}

func (b *browser) linkWorkspaceBillingContact(ctx context.Context, r *http.Request) (any, error) {
	var workspace, email string
	fields := map[string]*string{"workspace": &workspace, "billing_email": &email}
	if err := decodeOperatorInput(r, nil, fields); err != nil || !validCustomerWorkspace(workspace) || !contactEmail(email) {
		return nil, errOperatorInput
	}
	directory, ok := b.foundation.billingContactReader().(billingContactDirectory)
	if !ok {
		return nil, ErrDenied
	}
	return b.changeWorkspace(ctx, workspace, func(tx pgx.Tx, _ string, closed bool) (any, error) {
		if closed {
			return nil, errOperatorInput
		}
		var currentEmail string
		err := tx.QueryRow(ctx, `SELECT email FROM portal_contacts WHERE client_id=$1 FOR SHARE`, workspace).Scan(&currentEmail)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && currentEmail != email {
			return nil, errOperatorInput
		}
		if err != nil {
			return nil, err
		}
		lookup, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		contacts, err := directory.ListContacts(lookup)
		if err != nil {
			return nil, err
		}
		id, err := uniqueBillingContactID(contacts, email)
		if err != nil || id == "" || len(id) > 100 {
			return nil, errOperatorInput
		}
		if !b.operatorMutationAllowed(ctx, tx) {
			return nil, ErrDenied
		}
		if _, err := tx.Exec(ctx, `INSERT INTO portal_numina_contacts(client_id,contact_id)
 VALUES($1,$2) ON CONFLICT DO NOTHING`, workspace, id); err != nil {
			return nil, err
		}
		var linked string
		err = tx.QueryRow(ctx, `SELECT contact_id FROM portal_numina_contacts WHERE client_id=$1`, workspace).Scan(&linked)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && linked != id {
			return nil, errOperatorInput
		}
		return map[string]bool{"linked": true}, err
	})
}

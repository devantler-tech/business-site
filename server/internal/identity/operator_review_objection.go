package identity

import (
	"context"
	"net/http"
	"net/url"
)

const operatorReviewEmailOptOutPath = customerAccountsPath + "/review-email-opt-out"
const operatorReviewEmailOptOutAction = "customers.review-emails.opt-out"

func (b *browser) recordRequestedReviewEmailOptOut(w http.ResponseWriter, r *http.Request) {
	if !b.foundation.reviewInvitationPreferencesReady(r.Context()) {
		http.NotFound(w, r)
		return
	}
	var subject string
	status, _ := b.operatorCall(r, operatorReviewEmailOptOutAction, func(ctx context.Context, _ string) ([]byte, error) {
		directory := b.foundation.customers
		if humanOperatorAuthority(ctx) == nil || directory == nil {
			return nil, ErrDenied
		}
		if !onlyFields(r, "subject", "requested") || r.PostForm.Get("requested") != "yes" {
			return nil, errOperatorInput
		}
		subject = r.PostForm.Get("subject")
		id := customerAccountID(subject)
		if id == "" || !b.foundation.canInvite(subject, "client") {
			return nil, errOperatorInput
		}
		account, err := directory.Account(ctx, id)
		if err != nil {
			return nil, err
		}
		if account.ID != id {
			return nil, ErrDenied
		}
		setOperatorTarget(ctx, subject)
		return nil, b.recordReviewEmailObjection(ctx, Principal{issuer: b.foundation.broker.issuer, subject: subject})
	})
	if status != http.StatusOK {
		b.writeOperatorActionPage(w, r, status, nil)
		return
	}
	location := b.visible(customerAccountsPath) + "?" + url.Values{"lang": {language(r)}, "account": {subject}}.Encode()
	http.Redirect(w, r, location, http.StatusSeeOther)
}

func (b *browser) recordReviewEmailObjection(ctx context.Context, account Principal) error {
	tx, err := b.customerIdentityTransaction(ctx, account.subject)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var eligible bool
	if err = tx.QueryRow(ctx, `SELECT NOT `+customerDeletionExists+`
 AND NOT EXISTS (SELECT 1 FROM portal_memberships WHERE issuer=$1 AND subject=$2 AND role='operator')`,
		account.issuer, account.subject).Scan(&eligible); err != nil {
		return err
	}
	allowed := func() bool {
		return b.foundation.reviewInvitationPreferencesReady(ctx) && b.operatorMutationAllowed(ctx, tx)
	}
	if !eligible || !allowed() {
		return ErrDenied
	}
	if err := recordReviewInvitationOptOut(ctx, tx, account); err != nil {
		return err
	}
	if !allowed() {
		return ErrDenied
	}
	return tx.Commit(ctx)
}

package identity

import (
	"bytes"
	"context"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/justinas/nosurf"
	"github.com/open-feature/go-sdk/openfeature"
)

const reviewInvitationPreferencesPath = "/portal/email-preferences"

func (s *Foundation) reviewInvitationPreferencesReady(ctx context.Context) bool {
	if !s.ready(ctx) {
		return false
	}
	on, err := s.flags.BooleanValue(ctx, "portal-review-preferences", false, openfeature.NewEvaluationContext("", nil))
	return on && err == nil
}

func reviewInvitationOptedOut(ctx context.Context, db queryRower, p Principal) (bool, error) {
	var optedOut bool
	err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM portal_review_invitation_opt_outs WHERE issuer=$1 AND subject=$2)`,
		p.issuer, p.subject).Scan(&optedOut)
	return optedOut, err
}

func recordReviewInvitationOptOut(ctx context.Context, tx pgx.Tx, p Principal) error {
	_, err := tx.Exec(ctx, `INSERT INTO portal_review_invitation_opt_outs(issuer,subject) VALUES($1,$2) ON CONFLICT DO NOTHING`, p.issuer, p.subject)
	return err
}

// reviewPreferenceAuthority authorizes the sign-in account even when a client
// has no open workspace. Practice uses its own fictional account and store.
func (b *browser) reviewPreferenceAuthority(r *http.Request) (Principal, func(queryRower, bool) bool) {
	ctx := r.Context()
	if b.foundation.isCustomerView() {
		snapshot, ok := b.captureDurableResponse(ctx, b.contactAuthority(ctx, previewWorkspace))
		if !ok {
			return Principal{}, nil
		}
		return snapshot.original.principal, func(query queryRower, _ bool) bool {
			return b.durableSnapshotAllowed(ctx, snapshot, previewWorkspace, "client", query)
		}
	}
	account, ok := b.loadCustomerAccount(ctx)
	if !ok {
		return Principal{}, nil
	}
	return account.Principal, func(query queryRower, write bool) bool {
		if !write {
			return account.current(ctx, query)
		}
		var current bool
		return query.QueryRow(ctx, `SELECT NOT `+customerDeletionExists+`
 AND EXISTS(SELECT 1 FROM portal_sessions WHERE token=$3 AND data=$4 AND expiry>clock_timestamp() FOR SHARE)`,
			account.issuer, account.subject, account.key, account.data).Scan(&current) == nil &&
			current && ctx.Err() == nil && time.Now().Before(account.expires)
	}
}

func (b *browser) reviewInvitationPreferences(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !b.foundation.reviewInvitationPreferencesReady(ctx) {
		http.NotFound(w, r)
		return
	}
	p, allowed := b.reviewPreferenceAuthority(r)
	if allowed == nil {
		b.render(w, r, http.StatusForbidden, "error", "", "")
		return
	}
	optedOut, err := reviewInvitationOptedOut(ctx, b.foundation.pool, p)
	if err != nil {
		b.render(w, r, http.StatusServiceUnavailable, "unavailable", "", "")
		return
	}
	page := b.data(r, "email-preferences", "", nosurf.Token(r))
	if b.principal(ctx).membershipIncarnation != "" {
		page.ClientTasks = b.clientTasks(ctx, "contact")
		page.ClientTasks.Current = "location"
	}
	page.ReviewInvitationsOptedOut = optedOut
	page.Title, page.Intro = "Email preferences", ""
	if page.Lang == "da" {
		page.Title = "E-mailindstillinger"
	}
	var document bytes.Buffer
	if b.templates().ExecuteTemplate(&document, "portal.html", page) != nil ||
		!b.foundation.reviewInvitationPreferencesReady(ctx) || !allowed(b.foundation.pool, false) {
		b.render(w, r, http.StatusForbidden, "error", "", "")
		return
	}
	b.writeOperatorActionPage(w, r, http.StatusOK, document.Bytes())
}

func (b *browser) optOutOfReviewInvitations(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !b.foundation.reviewInvitationPreferencesReady(ctx) {
		http.NotFound(w, r)
		return
	}
	if !onlyFields(r) {
		b.render(w, r, http.StatusBadRequest, "error", "", "")
		return
	}
	p, allowed := b.reviewPreferenceAuthority(r)
	if allowed == nil {
		b.render(w, r, http.StatusForbidden, "error", "", "")
		return
	}
	tx, err := b.customerIdentityTransaction(ctx, p.subject)
	if err != nil {
		b.render(w, r, http.StatusServiceUnavailable, "unavailable", "", "")
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if !b.foundation.reviewInvitationPreferencesReady(ctx) || !allowed(tx, true) {
		b.render(w, r, http.StatusForbidden, "error", "", "")
		return
	}
	if err := recordReviewInvitationOptOut(ctx, tx, p); err != nil || tx.Commit(ctx) != nil {
		b.render(w, r, http.StatusServiceUnavailable, "unavailable", "", "")
		return
	}
	http.Redirect(w, r, reviewInvitationPreferencesPath+"?lang="+language(r), http.StatusSeeOther)
}

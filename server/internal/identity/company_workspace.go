package identity

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/justinas/nosurf"
)

const (
	companySessionKey   = "company_operator_incarnation"
	companyClientPrefix = "company-client:"
	companyEnterPath    = "/portal/company/enter"
	companyLeavePath    = "/portal/company/leave"
	companyGuardTimeout = 10 * time.Second
)

// The company's client membership is bound to the existing operator login.
// Its derived subject has no independent sign-in or invitation.
func companyClientSubject(owner string) string {
	return companyClientPrefix + base64.RawURLEncoding.EncodeToString(digest(owner))
}

func isCompanyClient(subject string) bool { return strings.HasPrefix(subject, companyClientPrefix) }

type companySessionContextKey struct{}
type companyFundingContextKey struct{}

// Error pages also render before the session middleware has loaded SCS.
func inCompanyWorkspace(ctx context.Context) bool {
	active, _ := ctx.Value(companySessionContextKey{}).(bool)
	return active
}

func (b *browser) companyOperator(ctx context.Context) Principal {
	incarnation := b.sessions.GetString(ctx, "membership_incarnation")
	if b.sessions.Exists(ctx, companySessionKey) {
		incarnation = b.sessions.GetString(ctx, companySessionKey)
	}
	return b.sessionPrincipal(
		b.sessions.GetString(ctx, "issuer"), b.sessions.GetString(ctx, "subject"), incarnation,
		b.sessions.GetInt64(ctx, "expires"), "",
	)
}

func (s *Foundation) companyWorkspaceReady(ctx context.Context) bool {
	// Filing and following real internal projects does not depend on checkout.
	return s != nil && s.pool != nil && s.pool.Stat().MaxConns() >= 2 && s.ready(ctx)
}

func (s *Foundation) companyOperatorAllowed(p Principal) bool {
	return p.issuer == s.broker.issuer && p.audience == s.broker.clientID && s.operators[p.subject] &&
		p.membershipIncarnation != "" && time.Now().Before(p.expires)
}

func (s *Foundation) lockCompanyOperator(ctx context.Context, tx pgx.Tx, p Principal) error {
	if !s.companyOperatorAllowed(p) {
		return ErrDenied
	}
	var incarnation string
	err := tx.QueryRow(ctx, `SELECT m.incarnation::text FROM portal_memberships m
 JOIN portal_workspaces w ON w.id=m.client_id
 WHERE m.issuer=$1 AND m.subject=$2 AND w.id=$3 AND m.role='operator' AND NOT m.revoked AND m.incarnation::text=$4 FOR SHARE OF m`,
		p.issuer, p.subject, operatorWorkspace, p.membershipIncarnation).Scan(&incarnation)
	if errors.Is(err, pgx.ErrNoRows) || ctx.Err() != nil || !time.Now().Before(p.expires) {
		return ErrDenied
	}
	return err
}

func lockInternalWorkspace(ctx context.Context, tx pgx.Tx) error {
	var allowed bool
	if err := tx.QueryRow(ctx, `SELECT `+companyWorkspaceLockFunction).Scan(&allowed); err != nil {
		return err
	}
	if !allowed {
		return ErrDenied
	}
	return nil
}

// Hold the current operator and the exact durable session across the normal
// customer handler. Ordering locks the funding grant in its own transaction.
func (b *browser) lockCompanyRequest(ctx context.Context) (context.Context, func(), error) {
	noRelease := func() {}
	if !b.foundation.companyWorkspaceReady(ctx) {
		return ctx, noRelease, ErrDenied
	}
	authority := b.contactAuthority(ctx, operatorWorkspace)
	owner := b.companyOperator(ctx)
	snapshot, ok := b.captureDurableResponse(ctx, authority)
	if !ok || authority.principal.subject != companyClientSubject(owner.subject) {
		return ctx, noRelease, ErrDenied
	}
	deadline := time.Now().Add(companyGuardTimeout)
	if authority.deadline.Before(deadline) {
		deadline = authority.deadline
	}
	if owner.expires.Before(deadline) {
		deadline = owner.expires
	}
	ctx, tx, release, err := b.beginSessionGuard(ctx, deadline)
	if err != nil {
		return ctx, release, err
	}
	err = b.foundation.lockCompanyOperator(ctx, tx, owner)
	if err == nil && (lockBrowserSession(ctx, tx, snapshot).IsZero() || !b.foundation.companyWorkspaceReady(ctx)) {
		err = ErrDenied
	}
	if err != nil {
		release()
		return ctx, noRelease, err
	}
	funded, err := internalFundingAllowed(ctx, tx, operatorWorkspace)
	if err != nil {
		release()
		return ctx, noRelease, err
	}
	return context.WithValue(ctx, companyFundingContextKey{}, funded), release, nil
}

func (b *browser) withCompanyWorkspace(table *routeTable, secured http.Handler) http.Handler {
	refuse := b.withCSRF(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.finishCompanyTransition(w, r, "", ErrDenied)
	}))
	unavailable := b.withCSRF(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.finishCompanyTransition(w, r, "", errTriageStorage)
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !b.sessions.Exists(r.Context(), companySessionKey) {
			secured.ServeHTTP(w, r)
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), companySessionContextKey{}, true))
		switch table.audience(r) {
		case sharedAudience:
			secured.ServeHTTP(w, r)
		case entryAudience:
			http.Redirect(w, r, "/portal/?lang="+language(r), http.StatusSeeOther)
		case companyCustomerAudience:
			if !b.foundation.companyTransactions.TryLock() {
				w.Header().Set("Retry-After", "1")
				unavailable.ServeHTTP(w, r)
				return
			}
			defer b.foundation.companyTransactions.Unlock()
			ctx, release, err := b.lockCompanyRequest(r.Context())
			defer release()
			if errors.Is(err, ErrDenied) {
				refuse.ServeHTTP(w, r)
				return
			}
			if err != nil {
				unavailable.ServeHTTP(w, r)
				return
			}
			secured.ServeHTTP(w, r.WithContext(ctx))
		default:
			refuse.ServeHTTP(w, r)
		}
	})
}

func (b *browser) enterCompanyWorkspace(w http.ResponseWriter, r *http.Request) {
	b.changeCompanyWorkspace(w, r, true)
}

func (b *browser) leaveCompanyWorkspace(w http.ResponseWriter, r *http.Request) {
	b.changeCompanyWorkspace(w, r, false)
}

func (b *browser) changeCompanyWorkspace(w http.ResponseWriter, r *http.Request, enter bool) {
	if !validCompanyForm(r) {
		b.render(w, r, http.StatusBadRequest, "error", "", "")
		return
	}
	if !b.foundation.companyTransactions.TryLock() {
		w.Header().Set("Retry-After", "1")
		b.finishCompanyTransition(w, r, "", errTriageStorage)
		return
	}
	defer b.foundation.companyTransactions.Unlock()
	path := "/portal/operator"
	if enter {
		path = "/portal/"
	}
	err := b.switchCompanyWorkspace(r.Context(), w, enter)
	if err == nil {
		b.csrf.RegenerateToken(w, r)
	}
	b.finishCompanyTransition(w, r, path, err)
}

func (b *browser) switchCompanyWorkspace(ctx context.Context, w http.ResponseWriter, enter bool) error {
	if b.sessions.Exists(ctx, companySessionKey) == enter || b.sessions.Exists(ctx, previewSessionKey) ||
		(enter && !b.foundation.companyWorkspaceReady(ctx)) {
		return ErrDenied
	}
	current, ok := b.captureDurableResponse(ctx, b.contactAuthority(ctx, operatorWorkspace))
	owner := b.companyOperator(ctx)
	if !ok || !b.foundation.companyOperatorAllowed(owner) {
		return ErrDenied
	}
	deadline, values, err := b.sessions.Codec.Decode(current.data)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	tx, err := b.foundation.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	if err = b.foundation.lockCompanyOperator(ctx, tx, owner); err != nil {
		return err
	}
	action := "company.leave"
	if enter {
		action = "company.enter"
		incarnation, err := companyClientMembership(ctx, tx, owner)
		if err != nil {
			return err
		}
		// Older releases see a membership that does not match the operator subject.
		// They require a new sign-in instead of reopening the operator workspace.
		values["membership_incarnation"] = incarnation
		values[companySessionKey] = owner.membershipIncarnation
	} else {
		values["membership_incarnation"] = owner.membershipIncarnation
		delete(values, companySessionKey)
	}
	data, err := b.sessions.Codec.Encode(deadline, values)
	if err != nil {
		return err
	}
	token := secret()
	key := base64.RawURLEncoding.EncodeToString(digest(token))
	updated, err := tx.Exec(ctx, `UPDATE portal_sessions SET token=$3,data=$4 WHERE token=$1 AND data=$2 AND expiry>clock_timestamp()`, current.key, current.data, key, data)
	if err != nil {
		return err
	}
	if updated.RowsAffected() != 1 || (enter && !b.foundation.companyWorkspaceReady(ctx)) ||
		!b.foundation.companyOperatorAllowed(owner) {
		return ErrDenied
	}
	if _, err := tx.Exec(ctx, operatorAuditInsert, owner.issuer, owner.subject, "operator", action, operatorWorkspace, "allowed"); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	b.sessions.WriteSessionCookie(ctx, w, token, deadline)
	return nil
}

func companyClientMembership(ctx context.Context, tx pgx.Tx, owner Principal) (string, error) {
	subject := companyClientSubject(owner.subject)
	if _, err := tx.Exec(ctx, `INSERT INTO portal_memberships(issuer,subject,client_id,role)
 VALUES($1,$2,$3,'client') ON CONFLICT DO NOTHING`, owner.issuer, subject, operatorWorkspace); err != nil {
		return "", err
	}
	var incarnation string
	err := tx.QueryRow(ctx, `SELECT incarnation::text FROM portal_memberships
 WHERE issuer=$1 AND subject=$2 AND client_id=$3 AND role='client' AND NOT revoked`, owner.issuer, subject, operatorWorkspace).Scan(&incarnation)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrDenied
	}
	return incarnation, err
}

func validCompanyForm(r *http.Request) bool {
	if r.ParseForm() != nil {
		return false
	}
	for key, values := range r.Form {
		if len(values) != 1 || (key != "csrf_token" && key != "lang") {
			return false
		}
	}
	return true
}

func (b *browser) finishCompanyTransition(w http.ResponseWriter, r *http.Request, path string, err error) {
	switch {
	case errors.Is(err, ErrDenied):
		b.render(w, r, http.StatusForbidden, "error", "", nosurf.Token(r))
	case err != nil:
		b.render(w, r, http.StatusServiceUnavailable, "unavailable", "", nosurf.Token(r))
	default:
		http.Redirect(w, r, path+"?lang="+language(r), http.StatusSeeOther)
	}
}

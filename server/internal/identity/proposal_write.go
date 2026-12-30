package identity

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var errProposalOrdered = errors.New("request already has an order")

const (
	auditOfferDraft    = "offers.revision.save"
	auditOfferShare    = "offers.share"
	auditOfferWithdraw = "offers.withdraw"
)

// Keep the event in the same transaction as the new immutable offer record.
func recordOperatorOffer(ctx context.Context, tx pgx.Tx, p Principal, action, id string, version int) error {
	if p.issuer == previewQuoteIssuer {
		return nil
	}
	target := id + "/" + strconv.Itoa(version)
	if _, err := tx.Exec(ctx, operatorAuditInsert, p.issuer, p.subject, "operator", action, target, "allowed"); err != nil {
		return errTriageStorage
	}
	return nil
}

// classifyWriteError maps a unique-key race to a conflict and hides other storage errors.
func classifyWriteError(err error) error {
	if err == nil {
		return nil
	}
	var conflict *pgconn.PgError
	if errors.As(err, &conflict) && conflict.Code == "23505" {
		return errProposalConflict
	}
	return errTriageStorage
}

// Check under the request lock so an order and a change to its offer cannot race.
func rejectOrderedProposalChange(ctx context.Context, tx pgx.Tx, id, client string) error {
	var ordered bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM portal_orders WHERE request_id=$1 AND client_id=$2)`, id, client).Scan(&ordered); err != nil {
		return errTriageStorage
	}
	if ordered {
		return errProposalOrdered
	}
	return nil
}

// beginProposalWrite joins both proposal writers to the same request lock and
// current operator membership. Callers retain their independent SDK gates.
func (s *Foundation) beginProposalWrite(ctx context.Context, p Principal, id string) (pgx.Tx, string, error) {
	if !opaqueRequestID.MatchString(id) {
		return nil, "", pgx.ErrNoRows
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, "", errTriageStorage
	}
	// Retain rollback responsibility until the caller receives the transaction,
	// including if a driver panics while the request/client join is being read.
	handedOff := false
	defer func() {
		if !handedOff {
			rollbackProposalWrite(ctx, tx)
		}
	}()
	client, err := lockProposalClient(ctx, tx, p, id)
	if err != nil {
		return nil, "", err
	}
	handedOff = true
	return tx, client, nil
}

// lockProposalClient holds the operator membership through the transaction and
// derives client scope from the immutable request, never from browser input.
func lockProposalClient(ctx context.Context, tx pgx.Tx, p Principal, id string) (string, error) {
	if err := lockProposalRequest(ctx, tx, id); err != nil {
		return "", err
	}
	var role, client string
	if err := tx.QueryRow(ctx, `SELECT role FROM portal_memberships WHERE issuer=$1 AND subject=$2 AND role='operator' AND NOT revoked AND ($3='' OR incarnation::text=$3) FOR SHARE`, p.issuer, p.subject, p.membershipIncarnation).Scan(&role); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrDenied
		}
		return "", errTriageStorage
	}
	if err := tx.QueryRow(ctx, `SELECT client_id FROM portal_requests q WHERE id=$1 AND NOT `+suggestionFeature, id).Scan(&client); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", err
		}
		return "", errTriageStorage
	}
	if p.issuer == previewQuoteIssuer && client != previewWorkspace {
		return "", pgx.ErrNoRows
	}
	return client, nil
}

// beginLockedProposalRequest owns the transaction until the caller's scope
// check succeeds. The request lock itself grants no record access.
func (s *Foundation) beginLockedProposalRequest(ctx context.Context, id string, checkScope func(pgx.Tx) (string, workMember, error)) (pgx.Tx, string, workMember, error) {
	if !opaqueRequestID.MatchString(id) {
		return nil, "", workMember{}, pgx.ErrNoRows
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, "", workMember{}, errTriageStorage
	}
	handedOff := false
	defer func() {
		if !handedOff {
			rollbackProposalWrite(ctx, tx)
		}
	}()
	if err := lockProposalRequest(ctx, tx, id); err != nil {
		return nil, "", workMember{}, err
	}
	client, viewer, err := checkScope(tx)
	if err != nil {
		return nil, "", workMember{}, err
	}
	handedOff = true
	return tx, client, viewer, nil
}

// lockProposalRequest serializes draft, visibility and client-consent decisions.
// It grants no role or record access; each caller separately locks its membership.
func lockProposalRequest(ctx context.Context, tx pgx.Tx, id string) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(1869820518,hashtext($1))`, id); err != nil {
		return errTriageStorage
	}
	return nil
}

// rollbackProposalWrite releases unfinished work. Commit determines success;
// pgx discards failed rollback connections, and committed transactions need none.
func rollbackProposalWrite(ctx context.Context, tx pgx.Tx) {
	_ = tx.Rollback(ctx)
}

// commitProposalWrite reevaluates the caller's SDK gate and expiry immediately
// before committing, preserving refusal after an in-flight authority change.
func commitProposalWrite(ctx context.Context, p Principal, tx pgx.Tx, ready func(context.Context) bool) error {
	if !ready(ctx) || !time.Now().Before(p.expires) {
		return ErrDenied
	}
	if err := tx.Commit(ctx); err != nil {
		return errTriageStorage
	}
	return nil
}

func (b *browser) proposalInboxError(w http.ResponseWriter, r *http.Request, err error, kind string, filter triageListQuery) {
	if !errors.Is(err, errProposalConflict) {
		b.proposalMutationResult(w, r, err, kind)
		return
	}
	page := b.data(r, kind, "", "")
	inbox := b.requestInbox()
	page.InboxReturnURL = b.visible(filter.url(inbox, page.Lang))
	other := "da"
	if page.Lang == "da" {
		other = "en"
	}
	page.LanguageURL = b.visible(filter.url(inbox, other))
	b.renderPortalPage(w, http.StatusConflict, page)
}

// proposalMutationResult preserves the shared conflict, missing-record and
// unavailable responses while each form keeps its own conflict presentation.
func (b *browser) proposalMutationResult(w http.ResponseWriter, r *http.Request, err error, conflict string) {
	if errors.Is(err, errProposalOrdered) {
		page := b.data(r, "proposal-ordered", "", "")
		page.Title, page.Intro = "The offer is read-only", ""
		if page.Lang == "da" {
			page.Title = "Tilbuddet kan ikke ændres"
		}
		page.RequestID = r.PathValue("id")
		b.renderPortalPage(w, http.StatusConflict, page)
		return
	}
	if errors.Is(err, errProposalConflict) {
		b.render(w, r, 409, conflict, "", "")
		return
	}
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		b.triageError(w, r, err)
		return
	}
	http.Redirect(w, r, b.requestInbox()+"/"+r.PathValue("id")+"?lang="+language(r), http.StatusSeeOther)
}

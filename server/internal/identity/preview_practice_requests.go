package identity

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
)

const (
	operatorRequestInbox = "/portal/operator/requests"
	practiceRequestInbox = "/portal/operator/practice/requests"
)

func (b *browser) requestInbox() string {
	if b.practice {
		return practiceRequestInbox
	}
	return operatorRequestInbox
}

func (b *browser) practiceRequests(action func(*browser, http.ResponseWriter, *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		practice := b.foundation.clientPreview
		if practice == nil || !b.foundation.triageReady(r.Context()) {
			http.NotFound(w, r)
			return
		}
		if b.principal(r.Context()).isClientPreview() {
			b.triageError(w, r, ErrDenied)
			return
		}
		ctx, release, err := b.lockUnifiedPreview(r.Context())
		if err != nil {
			b.triageError(w, r, err)
			return
		}
		defer release()
		if err := practice.verifyPreviewStore(ctx); err != nil {
			b.triageError(w, r, err)
			return
		}
		grant, _ := ctx.Value(previewAuthorityKey{}).(*previewAuthority)
		grant.practice, err = practice.practiceOperator(ctx, grant.operator)
		if err != nil {
			b.triageError(w, r, err)
			return
		}
		view := *b
		view.foundation = practice
		view.practice = true
		action(&view, w, r.WithContext(ctx))
	}
}

// Older practice stores only created an author when delivery windows were required.
// Initialize the same fictional author inside the verified store when needed.
func (s *Foundation) practiceOperator(ctx context.Context, operator Principal) (Principal, error) {
	if grant, ok := s.currentPreviewAuthority(ctx, operator); !ok || grant.session.original.principal != operator || !s.previewStoreVerified.Load() {
		return Principal{}, ErrDenied
	}
	actor := Principal{issuer: previewQuoteIssuer, subject: previewQuoteSubject, expires: operator.expires}
	err := s.pool.QueryRow(ctx, `SELECT incarnation::text FROM portal_memberships
 WHERE issuer=$1 AND subject=$2 AND client_id=$3 AND role='operator' AND NOT revoked`,
		actor.issuer, actor.subject, previewQuoteWorkspace).Scan(&actor.membershipIncarnation)
	if errors.Is(err, pgx.ErrNoRows) {
		err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			member, err := ensurePreviewQuoteAuthor(ctx, tx)
			actor.membershipIncarnation = member.Incarnation
			return err
		})
	}
	if err != nil {
		return Principal{}, errTriageStorage
	}
	return actor, nil
}

func (s *Foundation) practiceQuoteAuthority(ctx context.Context, p Principal, query privateResponseQuery) error {
	grant, _ := ctx.Value(previewAuthorityKey{}).(*previewAuthority)
	if grant == nil || grant.practice != p || p.issuer != previewQuoteIssuer || p.membershipIncarnation == "" {
		return ErrDenied
	}
	if _, ok := s.currentPreviewAuthority(ctx, grant.operator); !ok || grant.session.original.principal != grant.operator {
		return ErrDenied
	}
	var active bool
	err := query.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM portal_memberships
 WHERE issuer=$1 AND subject=$2 AND client_id=$3 AND role='operator' AND NOT revoked AND incarnation::text=$4)`,
		p.issuer, p.subject, previewQuoteWorkspace, p.membershipIncarnation).Scan(&active)
	if err != nil {
		return errTriageStorage
	}
	if !active || ctx.Err() != nil {
		return ErrDenied
	}
	return nil
}

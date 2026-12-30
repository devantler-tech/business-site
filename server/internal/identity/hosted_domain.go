package identity

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
	"golang.org/x/net/idna"
)

var hostedDomainName = idna.New(idna.MapForLookup(), idna.BidiRule(), idna.VerifyDNSLength(true))

func (s *Foundation) hostedDomainReady(ctx context.Context) bool {
	if s.flags == nil || !s.operatorProjectProgressReady(ctx) {
		return false
	}
	on, err := s.flags.BooleanValue(ctx, "portal-hosted-domain", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && on && ctx.Err() == nil
}

func (b *browser) submitHostedDomain(w http.ResponseWriter, r *http.Request) {
	if b.practice || !b.foundation.hostedDomainReady(r.Context()) {
		http.NotFound(w, r)
		return
	}
	runProjectProgressAction(b, w, r, parseHostedDomain, b.foundation.recordHostedDomain)
}

func parseHostedDomain(r *http.Request) (string, bool) {
	if !singleFormFields(r, "csrf_token", "lang", "domain") {
		return "", false
	}
	return canonicalHostedDomain(r.PostForm.Get("domain"))
}

func canonicalHostedDomain(input string) (string, bool) {
	domain, err := hostedDomainName.ToASCII(strings.TrimSuffix(strings.TrimSpace(input), "."))
	if err != nil {
		return "", false
	}
	lastDot := strings.LastIndexByte(domain, '.')
	if lastDot < 1 || strings.HasPrefix(domain, "www.") || !strings.ContainsAny(domain[lastDot+1:], "abcdefghijklmnopqrstuvwxyz") {
		return "", false
	}
	return domain, true
}

func (s *Foundation) recordHostedDomain(ctx context.Context, p Principal, id, input string, check workResponseCheck) error {
	domain, valid := canonicalHostedDomain(input)
	if !valid || p.viewer != nil || !s.hostedDomainReady(ctx) {
		return ErrDenied
	}
	review, err := s.beginProjectProgress(ctx, p, id)
	if err != nil {
		return err
	}
	defer review.close()
	result, err := review.tx.Exec(review.ctx, `INSERT INTO portal_hosted_domains AS saved (request_id,client_id,domain)
 SELECT o.request_id,o.client_id,$3 FROM portal_orders o
 WHERE (o.request_id,o.client_id)=($1,$2) AND `+liveHostedProject+`
 ON CONFLICT (request_id) DO UPDATE SET domain=excluded.domain
 WHERE saved.client_id=excluded.client_id`, id, review.client, domain)
	if err != nil {
		return errTriageStorage
	}
	if result.RowsAffected() == 0 {
		return errProposalConflict
	}
	return s.finishWorkResponse(review.ctx, p, review.tx, s.hostedDomainReady, time.Time{}, review.viewer.Client, check)
}

func (s *Foundation) readHostedDomain(ctx context.Context, p Principal, request, order string) (*string, error) {
	if p.viewer != nil || p.membershipIncarnation == "" {
		return nil, ErrDenied
	}
	var domain string
	err := s.pool.QueryRow(ctx, `SELECT coalesce(d.domain,'') FROM portal_orders o
 LEFT JOIN portal_hosted_domains d USING (request_id,client_id)
 WHERE (o.request_id,o.id)=($1,$2) AND `+liveHostedProject+`
 AND EXISTS (SELECT 1 FROM portal_memberships m WHERE (m.issuer,m.subject,m.incarnation)=($3,$4,$5::uuid)
 AND m.role='operator' AND NOT m.revoked)`, request, order, p.issuer, p.subject, p.membershipIncarnation).Scan(&domain)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, errTriageStorage
	}
	return &domain, nil
}

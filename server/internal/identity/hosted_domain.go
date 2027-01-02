package identity

// cspell:words tjekket endnu peger ikke sikre forbindelse klar virker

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
	if !b.foundation.hostedDomainReady(r.Context()) {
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
 ON CONFLICT (request_id) DO UPDATE SET domain=excluded.domain,
 revision=saved.revision+CASE WHEN saved.domain=excluded.domain THEN 0 ELSE 1 END,
 checked_at=CASE WHEN saved.domain=excluded.domain THEN saved.checked_at END,
 state=CASE WHEN saved.domain=excluded.domain THEN saved.state ELSE 'unchecked' END,
 www_state=CASE WHEN saved.domain=excluded.domain THEN saved.www_state ELSE 'unchecked' END
 WHERE saved.client_id=excluded.client_id`, id, review.client, domain)
	if err != nil {
		return errTriageStorage
	}
	if result.RowsAffected() == 0 {
		return errProposalConflict
	}
	return s.finishWorkResponse(review.ctx, p, review.tx, s.hostedDomainReady, time.Time{}, review.viewer.Client, check)
}

// domainStates is how far each name of a saved domain has come.
type domainStates struct {
	State, WWWState string
}

// Two missed checks must not leave the page claiming an old state.
const domainStateFields = `CASE WHEN d.checked_at>statement_timestamp()-interval '10 minutes' THEN d.state ELSE 'unchecked' END,
 CASE WHEN d.checked_at>statement_timestamp()-interval '10 minutes' THEN d.www_state ELSE 'unchecked' END`

type domainStateRow struct {
	Name, Text string
}

var domainStateTexts = map[string]map[string]string{
	"unchecked": {"en": "not checked", "da": "ikke tjekket"},
	"elsewhere": {"en": "doesn’t point to us yet", "da": "peger ikke på os endnu"},
	"waiting":   {"en": "points to us, and we are setting up the secure connection", "da": "peger på os, og vi gør den sikre forbindelse klar"},
	"works":     {"en": "works", "da": "virker"},
}

// rows names both addresses, so nobody has to guess which one is meant.
func (d domainStates) rows(name, lang string) []domainStateRow {
	if lang != "da" {
		lang = "en"
	}
	return []domainStateRow{{name, domainStateTexts[d.State][lang]}, {"www." + name, domainStateTexts[d.WWWState][lang]}}
}

// hostedDomain is what the operator sees. Domain is empty until one is saved.
type hostedDomain struct {
	Domain string
	domainStates
}

func (d hostedDomain) States(lang string) []domainStateRow { return d.rows(d.Domain, lang) }

func (s *Foundation) readHostedDomain(ctx context.Context, p Principal, request, order string) (*hostedDomain, error) {
	if p.viewer != nil || p.membershipIncarnation == "" {
		return nil, ErrDenied
	}
	var domain hostedDomain
	err := s.pool.QueryRow(ctx, `SELECT coalesce(d.domain,''),`+domainStateFields+` FROM portal_orders o
 LEFT JOIN portal_hosted_domains d USING (request_id,client_id)
 WHERE (o.request_id,o.id)=($1,$2) AND `+liveHostedProject+`
 AND EXISTS (SELECT 1 FROM portal_memberships m WHERE (m.issuer,m.subject,m.incarnation)=($3,$4,$5::uuid)
 AND m.role='operator' AND NOT m.revoked)`, request, order, p.issuer, p.subject, p.membershipIncarnation).Scan(&domain.Domain, &domain.State, &domain.WWWState)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, errTriageStorage
	}
	return &domain, nil
}

package identity

import (
	"context"
	"encoding/base32"
	"errors"
	"strconv"

	"github.com/jackc/pgx/v5"
)

// These are the fictional customer's starting quotes, one for each published offering.
// Scope, terms and prices are what a customer's own quote is drafted with, so there is
// no second price list. Nothing real is submitted or shared.
var previewFixtures = []struct{ product, title string }{
	{"website", "Demo website"},
	{"app", "Demo app"},
	{"service", "Demo service"},
}

const (
	previewQuoteIssuer    = "urn:devantler:preview"
	previewQuoteSubject   = "preview:fictional-operator"
	previewQuoteWorkspace = "preview-quote-author"
)

func ensurePreviewQuoteAuthor(ctx context.Context, tx pgx.Tx) (workMember, error) {
	actor := workMember{Issuer: previewQuoteIssuer, Subject: previewQuoteSubject, Client: previewQuoteWorkspace}
	if _, err := tx.Exec(ctx, `INSERT INTO portal_memberships(issuer,subject,client_id,role)
 VALUES($1,$2,$3,'operator') ON CONFLICT DO NOTHING`, actor.Issuer, actor.Subject, actor.Client); err != nil {
		return workMember{}, err
	}
	err := tx.QueryRow(ctx, `SELECT incarnation::text FROM portal_memberships
 WHERE issuer=$1 AND subject=$2 AND client_id=$3 AND role='operator' AND NOT revoked FOR SHARE`,
		actor.Issuer, actor.Subject, actor.Client).Scan(&actor.Incarnation)
	return actor, err
}

func seedPreviewFixtures(ctx context.Context, tx pgx.Tx, client string, paceOffer, withDelivery bool) error {
	actor := workMember{Issuer: previewQuoteIssuer, Subject: previewQuoteSubject}
	if withDelivery {
		// The reserved issuer attests fictional quotes in the verified practice
		// store. The configured OIDC issuer remains the sole sign-in authority.
		var err error
		actor, err = ensurePreviewQuoteAuthor(ctx, tx)
		if err != nil {
			return err
		}
	}
	for _, fixture := range previewFixtures {
		quote, offered := generatedProposal(fixture.product, fixture.title, "en", paceOffer)
		if !offered {
			return ErrDenied
		}
		if withDelivery {
			quote.ContentFormat = 2
			quote.Service = proposalServiceTerms{Kind: proposalServiceSoftware, DeliveryDays: 21}
		}
		quote, err := prepareProposalContract(quote)
		if err != nil {
			return err
		}
		id, err := unusedPreviewFixture(ctx, tx, fixture.product, quote)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `WITH requested AS (
  INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
  VALUES($1,$2,$1,$3,$4,'Fictional request for testing the client portal.')
  ON CONFLICT(id) DO NOTHING RETURNING id
), quoted AS (
  INSERT INTO portal_proposals(request_id,client_id,version,expected_version,submission_key,
    operator_issuer,operator_subject,scope,deliverables,currency,one_time_minor,monthly_minor,one_time_terms,monthly_terms,
    content_format,service_kind,duration_minutes,content_sha256,delivery_days)
  SELECT id,$2,1,0,$1,$16,$17,$5,$6,$7,$8,$9,$10,$11,
    $12,NULLIF($13,''),CASE WHEN $12=2 THEN 0 END,NULLIF($14,''),NULLIF($15,0) FROM requested
  RETURNING request_id
)
INSERT INTO portal_proposal_visibility(request_id,client_id,event,expected_event,proposal_version,expected_proposal,
  action,submission_key,operator_issuer,operator_subject,operator_client,operator_incarnation,content_hash)
SELECT request_id,$2,1,0,1,1,'share',$1,$16,$17,NULLIF($18,''),NULLIF($19,'')::uuid,NULLIF($14,'') FROM quoted`,
			id, client, fixture.product, fixture.title, quote.Scope, quote.Deliverables, quote.Currency,
			quote.OneTimeMinor, quote.MonthlyMinor, quote.OneTimeTerms, quote.MonthlyTerms,
			quote.ContentFormat, quote.Service.Kind, quote.ContentSHA256, quote.Service.DeliveryDays,
			actor.Issuer, actor.Subject, actor.Client, actor.Incarnation)
		if err != nil {
			return err
		}
		var seeded bool
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM portal_requests r
 JOIN portal_proposals p ON p.request_id=r.id AND p.client_id=r.client_id AND p.version=1
 JOIN portal_proposal_visibility v ON v.request_id=r.id AND v.client_id=r.client_id AND v.event=1
 WHERE r.id=$1 AND r.client_id=$2 AND r.product=$3 AND p.operator_issuer=$4 AND p.operator_subject=$5
 AND v.action='share' AND v.proposal_version=1)`, id, client, fixture.product, actor.Issuer, actor.Subject).Scan(&seeded)
		if err != nil {
			return err
		}
		if !seeded {
			return ErrDenied
		}
	}
	return nil
}

// unusedPreviewFixture names the product's first quote that is still a quote for what is
// offered now. One that was ordered or cancelled stays as it is, like a customer's, and
// so does one from before the offer changed. The next takes its place.
func unusedPreviewFixture(ctx context.Context, tx pgx.Tx, product string, quote projectProposal) (string, error) {
	for n := 1; n <= 1000; n++ {
		name := "client-preview-v1:" + product
		if n > 1 {
			name += ":" + strconv.Itoa(n)
		}
		id := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(digest(name))[:26]
		var used bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM portal_orders WHERE request_id=$1)
 OR EXISTS(SELECT 1 FROM portal_request_closures WHERE request_id=$1)
 OR EXISTS(SELECT 1 FROM portal_proposals WHERE request_id=$1 AND version=1
  AND (scope,deliverables,one_time_minor,monthly_minor,one_time_terms,monthly_terms,content_format,COALESCE(delivery_days,0))
    IS DISTINCT FROM ($2,$3,$4::bigint,$5::bigint,$6,$7,$8::integer,$9::integer))`,
			id, quote.Scope, quote.Deliverables, quote.OneTimeMinor, quote.MonthlyMinor, quote.OneTimeTerms, quote.MonthlyTerms,
			quote.ContentFormat, quote.Service.DeliveryDays).Scan(&used); err != nil || !used {
			return id, err
		}
	}
	return "", errors.New("too many used preview quotes")
}

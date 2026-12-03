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

func seedPreviewFixtures(ctx context.Context, tx pgx.Tx, client string, paceOffer bool) error {
	for _, fixture := range previewFixtures {
		quote, offered := generatedProposal(fixture.product, fixture.title, "en", paceOffer)
		if !offered {
			return ErrDenied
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
    operator_issuer,operator_subject,scope,deliverables,currency,one_time_minor,monthly_minor,one_time_terms,monthly_terms)
  SELECT id,$2,1,0,$1,'urn:devantler:preview','preview:fictional-operator',$5,$6,$7,$8,$9,$10,$11 FROM requested
  RETURNING request_id
)
INSERT INTO portal_proposal_visibility(request_id,client_id,event,expected_event,proposal_version,expected_proposal,
  action,submission_key,operator_issuer,operator_subject)
SELECT request_id,$2,1,0,1,1,'share',$1,'urn:devantler:preview','preview:fictional-operator' FROM quoted`,
			id, client, fixture.product, fixture.title, quote.Scope, quote.Deliverables, quote.Currency,
			quote.OneTimeMinor, quote.MonthlyMinor, quote.OneTimeTerms, quote.MonthlyTerms)
		if err != nil {
			return err
		}
		var seeded bool
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM portal_requests r
 JOIN portal_proposals p ON p.request_id=r.id AND p.client_id=r.client_id AND p.version=1
 JOIN portal_proposal_visibility v ON v.request_id=r.id AND v.client_id=r.client_id AND v.event=1
 WHERE r.id=$1 AND r.client_id=$2 AND r.product=$3 AND p.operator_subject='preview:fictional-operator'
 AND v.action='share' AND v.proposal_version=1)`, id, client, fixture.product).Scan(&seeded)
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
  AND (scope,deliverables,one_time_minor,monthly_minor,one_time_terms,monthly_terms) IS DISTINCT FROM ($2,$3,$4::bigint,$5::bigint,$6,$7))`,
			id, quote.Scope, quote.Deliverables, quote.OneTimeMinor, quote.MonthlyMinor, quote.OneTimeTerms, quote.MonthlyTerms).Scan(&used); err != nil || !used {
			return id, err
		}
	}
	return "", errors.New("too many used preview quotes")
}

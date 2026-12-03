package identity

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestOperatorCustomerViewQuotesWhatIsPublished keeps the fictional quotes in step with
// the offers, instead of beside them.
func TestOperatorCustomerViewQuotesWhatIsPublished(t *testing.T) {
	b := newBrowserFixture(t)
	b.invite(customerSubject, "fixture-client", "client")
	seed := func(want int) {
		t.Helper()
		if err := pgx.BeginFunc(t.Context(), b.pool, func(tx pgx.Tx) error { return seedPreviewFixtures(t.Context(), tx, "fixture-client", false, false) }); err != nil {
			t.Fatal(err)
		}
		var quotes int
		if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_proposal_visibility WHERE action='share'`).Scan(&quotes); err != nil || quotes != want {
			t.Fatalf("%d shared quotes, want %d: %v", quotes, want, err)
		}
	}
	seed(len(offerings.Offerings))
	for _, offer := range offerings.Offerings {
		var got projectProposal
		if err := b.pool.QueryRow(t.Context(), `SELECT p.scope,p.deliverables,p.currency,p.one_time_minor,p.monthly_minor,p.one_time_terms,p.monthly_terms
 FROM portal_proposals p JOIN portal_requests q ON q.id=p.request_id WHERE q.product=$1`, offer.ID).Scan(&got.Scope, &got.Deliverables, &got.Currency,
			&got.OneTimeMinor, &got.MonthlyMinor, &got.OneTimeTerms, &got.MonthlyTerms); err != nil {
			t.Fatalf("%s has no quote to try: %v", offer.ID, err)
		}
		if want, _ := generatedProposal(offer.ID, "Demo "+offer.ID, "en", false); got != want {
			t.Errorf("%s is quoted as %+v, and offered as %+v", offer.ID, got, want)
		}
	}
	seed(len(offerings.Offerings))
	if _, err := migrationDB(t).Exec(t.Context(), `UPDATE portal_proposals SET monthly_minor=monthly_minor+100
 WHERE request_id=(SELECT id FROM portal_requests WHERE product='app')`); err != nil {
		t.Fatal(err)
	}
	seed(len(offerings.Offerings) + 1)
	seed(len(offerings.Offerings) + 1)
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_request_closures(request_id,client_id,client_issuer,client_subject,agreed_notice)
 SELECT id,client_id,$1,$2,'What cancelling means.' FROM portal_requests WHERE product='website'`, b.f.issuer, customerSubject); err != nil {
		t.Fatal(err)
	}
	seed(len(offerings.Offerings) + 2)
	seed(len(offerings.Offerings) + 2)
}

// TestOperatorSupportViewShowsACancellationAsTheClientSeesIt: to the client, a request
// they cancelled has no quote.
func TestOperatorSupportViewShowsACancellationAsTheClientSeesIt(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_memberships(issuer,subject,client_id,role) VALUES ($1,$2,'fixture-client','client')`, b.f.issuer, customerSubject); err != nil {
		t.Fatal(err)
	}
	if err := pgx.BeginFunc(t.Context(), b.pool, func(tx pgx.Tx) error { return seedPreviewFixtures(t.Context(), tx, "fixture-client", false, false) }); err != nil {
		t.Fatal(err)
	}
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-requests", "portal-triage", "portal-proposals", "portal-proposal-sharing", "portal-support"}, []any{true, true, true, true, true, true})
	form := url.Values{"subject": {customerSubject}, "workspace": {"fixture-client"}, "case": {"CASE-1234"}, "confirmed": {"yes"}, "csrf_token": {b.csrf("/portal/")}}
	shows := func(lang, shared string, quotes int, cancelled string, cancellations int) {
		t.Helper()
		status, page, _ := b.request(http.MethodPost, "/portal/operator/support?lang="+lang, form, b.site.URL)
		if status != http.StatusOK || strings.Count(page, ">"+shared+"<") != quotes || strings.Count(page, ">"+cancelled+"<") != cancellations {
			t.Errorf("%s: %d, with %d × %s and %d × %s", lang, status, strings.Count(page, ">"+shared+"<"), shared, strings.Count(page, ">"+cancelled+"<"), cancelled)
		}
	}
	shows("en", "Proposal shared", 3, "Cancelled by the client", 0)
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_request_closures(request_id,client_id,client_issuer,client_subject,agreed_notice)
 SELECT id,client_id,$1,$2,'What cancelling means.' FROM portal_requests WHERE product='service'`, b.f.issuer, customerSubject); err != nil {
		t.Fatal(err)
	}
	shows("en", "Proposal shared", 2, "Cancelled by the client", 1)
	shows("da", "Tilbud delt", 2, "Annulleret af kunden", 1)
	// A request that the operator closed was not cancelled, and the client sees its quote.
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject)
 SELECT id,client_id,$1,$2 FROM portal_requests WHERE product='app'`, b.f.issuer, operatorSubject); err != nil {
		t.Fatal(err)
	}
	shows("en", "Proposal shared", 2, "Cancelled by the client", 1)
}

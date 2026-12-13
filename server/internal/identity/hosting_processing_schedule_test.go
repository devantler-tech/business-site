package identity

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

var fixtureProcessingSchedule = processingSchedule{
	English: "Fictional project processing schedule for the bakery site.",
	Danish:  "Aftale til test. Projekt A.",
}

func addFixtureProcessingSchedule(form url.Values) {
	form.Set("processing_schedule_en", fixtureProcessingSchedule.English)
	form.Set("processing_schedule_da", fixtureProcessingSchedule.Danish)
}

func TestNewHostedOrderRequiresItsProjectSchedule(t *testing.T) {
	b := sharingFixtureWithSchedule(t, false)
	acceptanceFixtureForDraft(t, b)
	acceptFixtureForBilling(t, b)
	path := "/portal/requests/" + proposalRequestID
	status, body, _ := b.request(http.MethodGet, path, nil, "")
	if status != http.StatusOK || strings.Contains(body, `id="order-boundary"`) ||
		!strings.Contains(body, "Hosting checkout is unavailable until the data processing agreement is ready.") {
		t.Errorf("hosted project without its schedule showed an unexpected checkout state: %d", status)
	}
	var acceptance string
	if err := b.pool.QueryRow(t.Context(), `SELECT id FROM portal_proposal_acceptances WHERE request_id=$1`, proposalRequestID).Scan(&acceptance); err != nil {
		t.Fatal(err)
	}
	_, legacyTerms := b.svc.termsFor("en", true)
	form := url.Values{"csrf_token": {b.csrf("/portal/contact")}, "lang": {"en"},
		"acceptance": {acceptance}, "terms_hash": {legacyTerms}, "collection": {"invoice"}}
	status, _, _ = b.request(http.MethodPost, path+"/orders", form, b.site.URL)
	var orders, confirmations int
	if err := b.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_orders),
		(SELECT count(*) FROM portal_mail_outbox WHERE kind='order-confirmation')`).Scan(&orders, &confirmations); err != nil {
		t.Fatal(err)
	}
	if status != http.StatusServiceUnavailable || orders != 0 || confirmations != 0 {
		t.Errorf("hosted checkout without schedule: POST=%d, orders=%d, confirmations=%d", status, orders, confirmations)
	}
}

func TestOperatorSavesCompleteProcessingScheduleWithOfferVersion(t *testing.T) {
	b := proposalFixture(t)
	form := serviceProposalForm(t, b, proposalServiceSoftware)
	addFixtureProcessingSchedule(form)
	form.Del("processing_schedule_da")
	path := "/portal/operator/requests/" + proposalRequestID + "/proposals"
	status, body, _ := b.request(http.MethodPost, path, form, b.site.URL)
	if status != http.StatusBadRequest || !strings.Contains(body, fixtureProcessingSchedule.English) {
		t.Fatalf("partially completed schedule was not returned for correction: %d", status)
	}
	addFixtureProcessingSchedule(form)
	saveFixtureProposal(t, b, form)
	p := authenticateExistingMember(t, b, "proposal-operator")
	rows, err := b.svc.readProposals(t.Context(), p, proposalRequestID)
	if err != nil || len(rows) != 1 || rows[0].Processing != fixtureProcessingSchedule {
		t.Fatalf("saved proposal did not retain both schedule texts: %v", err)
	}
	original := rows[0]
	original.Processing = processingSchedule{}
	if hash, err := proposalContentHash(original); err != nil || hash == rows[0].ContentSHA256 {
		t.Fatalf("saved offer hash did not bind the processing schedule: %v", err)
	}
	form.Set("processing_schedule_en", "Different processing instructions")
	if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusConflict {
		t.Fatalf("same-key retry with another schedule returned %d", status)
	}
}

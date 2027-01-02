package identity

import (
	"net/http"
	"testing"
)

func TestPaceOrderUsesTheRevisedProduct(t *testing.T) {
	b := newBrowserFixture(t)
	sharingFlags(t, b, true, true, true, true, true)
	fixtureExec(t, b.pool, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
 VALUES($1,'private-client-key',$1,'other','Booking tools','Help with bookings')`, proposalRequestID)
	customer := triageSignIn(t, b, "revision-customer", "private-client-key", "client")
	edit := invoicePacePath + "/edit"
	revision := revisionForm(t, b, edit)
	revision.Set("product", "app")
	if status, _, _ := b.request(http.MethodPost, edit, revision, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("changing the request to an app returned %d", status)
	}

	triageSignIn(t, b, "proposal-operator", "operator-workspace", "operator")
	offer := proposalForm(t, b)
	offer.Set("request_revision", "1")
	saveFixtureProposal(t, b, offer)
	saveVisibility(t, b, visibilityForm(t, b, "0", "1", "1", "share"))
	b.client = customer
	acceptanceFlags(t, b, true, true, true, true, true, true)
	acceptFixtureForBilling(t, b)
	placeInvoiceOrder(t, b)
	completeFixtureOrder(t)
	if err := b.svc.LinkOrderTerms(checkoutFixtureTerms(fixtureTermsEN, fixtureTermsDA, true)); err != nil {
		t.Fatal(err)
	}
	setPacePurchaseFixture(t, b, false, true)
	fields := paceInvoiceForm(t, b, "pace-slow")
	submitPaceChange(t, b, fields)
	var count int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_pace_agreements WHERE order_id=$1 AND addon_id=$2`,
		fields.Get("order"), fields.Get("pace")).Scan(&count); err != nil || count != 1 {
		t.Fatalf("the Pace shown for the revised app produced %d agreements: %v", count, err)
	}
}

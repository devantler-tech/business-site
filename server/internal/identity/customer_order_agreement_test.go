// cspell:words hente

package identity

import (
	"net/http"
	"strings"
	"testing"
)

func TestCustomerOrderAgreementKeepsFrozenTermsAvailableToTheBuyer(t *testing.T) {
	b := billingFixture(t)
	requestPath := "/portal/requests/" + proposalRequestID
	agreementPath := requestPath + "/agreement"
	if status, _, _ := b.request("GET", agreementPath, nil, ""); status != http.StatusNotFound {
		t.Fatalf("agreement was available before ordering: %d", status)
	}
	for _, trial := range []struct{ lang, guidance string }{
		{"en", "You can order in Danish or English"},
		{"da", "Bestilling kan ske på dansk eller engelsk"},
	} {
		_, checkout := orderFormFields(t, b, trial.lang)
		if !strings.Contains(checkout, trial.guidance) {
			t.Errorf("%s checkout did not explain how to order", trial.lang)
		}
	}

	placeConfirmationOrder(t, b, "da")
	var original string
	if err := b.pool.QueryRow(t.Context(), `SELECT body FROM portal_mail_outbox
 WHERE kind='order-confirmation' AND order_id=$1`, orderID(t, b)).Scan(&original); err != nil {
		t.Fatal(err)
	}
	if err := b.svc.LinkOrderTerms(checkoutFixtureTerms(fixtureTermsEN+"\nNew terms", fixtureTermsDA+"\nNye vilkår", false)); err != nil {
		t.Fatal(err)
	}
	billingFlags(t, b, false)
	for _, trial := range []struct{ lang, label, note string }{
		{"en", "Download your order confirmation", "Only the person who ordered"},
		{"da", "Hent din ordrebekræftelse", "Kun den, der bestilte"},
	} {
		status, receipt, _ := b.request("GET", requestPath+"?lang="+trial.lang, nil, "")
		if status != http.StatusOK || !strings.Contains(receipt, trial.label) || strings.Contains(receipt, trial.note) {
			t.Errorf("%s receipt lost the agreement after ordering was disabled: %d", trial.lang, status)
		}
	}
	status, body, headers := b.request("GET", agreementPath+"?lang=en", nil, "")
	if status != http.StatusOK || body != original ||
		headers.Get("Content-Type") != "text/plain; charset=utf-8" ||
		!strings.HasPrefix(headers.Get("Content-Disposition"), "attachment; ") ||
		!strings.Contains(headers.Get("Cache-Control"), "no-store") {
		t.Fatalf("download did not preserve the buyer's original private confirmation: %d", status)
	}

	for _, trial := range []struct{ subject, workspace string }{
		{"same-workspace-control", "private-client-key"},
		{"foreign-workspace-control", "other-workspace"},
	} {
		b.signOut()
		b.as(trial.subject)
		b.finish(b.startInvited(trial.subject, trial.workspace, "client"))
		status, body, _ := b.request("GET", agreementPath, nil, "")
		if status != http.StatusNotFound || body == original {
			t.Errorf("a different customer could read the agreement: %d", status)
		}
		for lang, note := range map[string]string{"en": "Only the person who ordered can download the order confirmation.", "da": "Kun den, der bestilte, kan hente ordrebekræftelsen."} {
			_, receipt, _ := b.request("GET", requestPath+"?lang="+lang, nil, "")
			if strings.Contains(receipt, requestPath+"/agreement") {
				t.Errorf("%s: a different customer received the agreement link", lang)
			}
			if member := trial.workspace == "private-client-key"; strings.Contains(receipt, note) != member {
				t.Errorf("%s: explanation shown=%t in workspace %s", lang, !member, trial.workspace)
			}
		}
	}
}

func TestCustomerOrderAgreementFollowsTheBuyerWhenAnotherMemberAccepted(t *testing.T) {
	b := billingFixture(t)
	b.signOut()
	const buyer = "order-placing-member"
	b.as(buyer)
	b.finish(b.startInvited(buyer, "private-client-key", "client"))
	placeConfirmationOrder(t, b, "en")

	path := "/portal/requests/" + proposalRequestID + "/agreement"
	if status, body, _ := b.request("GET", path, nil, ""); status != http.StatusOK || !strings.Contains(body, fixtureTermsEN) {
		t.Errorf("the member who ordered could not download the agreement: %d", status)
	}

	b.signOut()
	b.as("consent-client") // This member accepted the proposal in billingFixture.
	b.finish(b.start())
	if status, body, _ := b.request("GET", path, nil, ""); status != http.StatusNotFound || strings.Contains(body, fixtureTermsEN) {
		t.Errorf("the member who only accepted the proposal received the private download: %d", status)
	}
}

func TestCustomerOrderAgreementRefusesRevocationAfterTheBodyIsRead(t *testing.T) {
	b := billingFixture(t)
	placeConfirmationOrder(t, b, "en")
	var buyer string
	if err := b.pool.QueryRow(t.Context(), `SELECT client_subject FROM portal_orders WHERE id=$1`,
		orderID(t, b)).Scan(&buyer); err != nil {
		t.Fatal(err)
	}
	path := "/portal/requests/" + proposalRequestID + "/agreement"
	status, body := requestAfterReadRevocation(t, b, "SELECT body FROM portal_mail_outbox", path, buyer)
	if status != http.StatusForbidden || strings.Contains(body, fixtureTermsEN) {
		t.Fatalf("revoked membership received the confirmation: %d", status)
	}
}

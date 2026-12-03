package identity

import (
	"net/http"
	"strings"
	"testing"
)

func TestCheckoutServiceAreaAppearsBeforeAcceptingAndOrdering(t *testing.T) {
	b := acceptanceFixture(t)
	billingFlags(t, b, true)
	confirmationFixture(t, b)
	path := "/portal/requests/" + proposalRequestID
	checkCheckoutServiceArea(t, b, path, path+`/proposal-review"`)
	if status, _, _ := b.request(http.MethodPost, path+"/proposal-acceptance", acceptanceForm(t, b), b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the buyer could not accept the proposal: %d", status)
	}
	checkCheckoutServiceArea(t, b, path, `id="order-boundary"`)

	billingFlags(t, b, false)
	checkCheckoutServiceArea(t, b, path, "")
	billingFlags(t, b, true)
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_contacts(client_id,name,email,company,revision)
 VALUES('private-client-key','Fictional Client','client@example.invalid','',1)`); err != nil {
		t.Fatal(err)
	}
	placeInvoiceOrder(t, b)
	checkCheckoutServiceArea(t, b, path, "")
}

func TestCheckoutServiceAreaIsHiddenUntilAProposalIsShared(t *testing.T) {
	b := proposalFixture(t)
	billingFlags(t, b, true)
	confirmationFixture(t, b)
	saveFixtureProposal(t, b, proposalForm(t, b))
	triageSignIn(t, b, "unshared-quote-client", "private-client-key", "client")
	checkCheckoutServiceArea(t, b, "/portal/requests/"+proposalRequestID, "")
}

func checkCheckoutServiceArea(t *testing.T, b *browserFixture, path, before string) {
	t.Helper()
	const area = `id="checkout-service-area"`
	for _, trial := range []struct{ lang, markets, exception string }{
		{"en", "customers in Denmark and the rest of the EU", "Projects outside the EU need a separate assessment"},
		{"da", "kunder i Danmark og resten af EU", "Projekter uden for EU kræver en særskilt vurdering"},
	} {
		body := mustPage(t, b, path+"?lang="+trial.lang)
		if before == "" {
			if strings.Contains(body, area) {
				t.Errorf("%s service area was shown without active ordering", trial.lang)
			}
			continue
		}
		index, boundary := strings.Index(body, area), strings.Index(body, before)
		if index < 0 || boundary <= index || strings.Count(body, area) != 1 ||
			!strings.Contains(body[index:boundary], trial.markets) || !strings.Contains(body[index:boundary], trial.exception) {
			t.Errorf("%s service area and exception were not shown before the order step", trial.lang)
		}
	}
}

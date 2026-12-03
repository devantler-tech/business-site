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
	checkCheckoutReviewServiceArea(t, b, path, true)
	billingFlags(t, b, false)
	checkCheckoutReviewServiceArea(t, b, path, false)
	billingFlags(t, b, true)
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
	for _, lang := range []string{"en", "da"} {
		checkServiceAreaBefore(t, mustPage(t, b, path+"?lang="+lang), lang, before)
	}
}

func checkCheckoutReviewServiceArea(t *testing.T, b *browserFixture, path string, available bool) string {
	t.Helper()
	var englishReview string
	for _, lang := range []string{"da", "en"} {
		form := workNativeForm(t, mustPage(t, b, path+"?lang="+lang), "proposal-review")
		status, body, _ := b.request(http.MethodPost, path+"/proposal-review", form, b.site.URL)
		before := path + `/proposal-acceptance"`
		if status != http.StatusOK || !strings.Contains(body, before) {
			t.Fatalf("%s proposal review failed: %d", lang, status)
		}
		if !available {
			before = ""
		}
		checkServiceAreaBefore(t, body, lang, before)
		if lang == "en" {
			englishReview = body
		}
	}
	return englishReview
}

func checkServiceAreaBefore(t *testing.T, body, lang, before string) {
	t.Helper()
	const area = `id="checkout-service-area"`
	if before == "" {
		if strings.Contains(body, area) {
			t.Errorf("%s service area was shown without active ordering", lang)
		}
		return
	}
	markets, exception := "customers in Denmark and the rest of the EU", "Projects outside the EU need a separate assessment"
	if lang == "da" {
		markets, exception = "kunder i Danmark og resten af EU", "Projekter uden for EU kræver en særskilt vurdering"
	}
	index, boundary := strings.Index(body, area), strings.Index(body, before)
	if index < 0 || boundary <= index || strings.Count(body, area) != 1 ||
		!strings.Contains(body[index:boundary], markets) || !strings.Contains(body[index:boundary], exception) {
		t.Errorf("%s service area and exception were not shown before the confirmation or order step", lang)
	}
}

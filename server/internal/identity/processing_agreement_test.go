package identity

import (
	"net/http"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/webapp"
)

func TestHostedOrderRequiresProcessingAgreement(t *testing.T) {
	b := billingFixture(t)
	path := "/portal/requests/" + proposalRequestID
	stale := orderForm(t, b, "en")
	if err := b.svc.LinkOrderTerms(webapp.TermsSnapshot{Text: [2]string{fixtureTermsEN, fixtureTermsDA}}); err != nil {
		t.Fatal(err)
	}

	if status, _, _ := b.request(http.MethodPost, path+"/orders", stale, b.site.URL); status != http.StatusServiceUnavailable {
		t.Fatalf("hosted order without processing agreement returned %d", status)
	}
	if status, body, _ := b.request(http.MethodGet, path, nil, ""); status != http.StatusOK ||
		strings.Contains(body, `name="terms_hash"`) || strings.Contains(body, `id="order-boundary"`) ||
		strings.Contains(body, "until the complete agreement terms can be confirmed by email") ||
		!strings.Contains(body, "Hosting checkout is unavailable until the data processing agreement is ready.") {
		t.Fatalf("processing agreement hold was not shown on the request: %d", status)
	}
	var orders, confirmations int
	if err := b.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_orders),
		(SELECT count(*) FROM portal_mail_outbox WHERE kind='order-confirmation')`).Scan(&orders, &confirmations); err != nil ||
		orders != 0 || confirmations != 0 {
		t.Fatalf("refused hosted order created orders=%d confirmations=%d, error %v", orders, confirmations, err)
	}
}

func TestStandaloneOrderCanProceedWithoutAProcessingAgreement(t *testing.T) {
	b := proposalFixture(t)
	form := serviceProposalForm(t, b, proposalServiceSoftware)
	form.Set("monthly_dkk", "0")
	dropFixtureProcessingSchedule(form)
	form.Set("monthly_terms", "No recurring charge")
	saveFixtureProposal(t, b, form)
	billingFlags(t, b, true)
	operator := authenticateExistingMember(t, b, "proposal-operator")
	draft := visibilityDecision{ExpectedProposal: 1, Proposal: 1, Action: "share", Key: secret()}
	if err := b.svc.persistVisibilityChecked(t.Context(), operator, proposalRequestID, draft, nil); err != nil {
		t.Fatal(err)
	}
	triageSignIn(t, b, "standalone-client", "private-client-key", "client")
	path := "/portal/requests/" + proposalRequestID
	if status, _, _ := b.request(http.MethodPost, path+"/proposal-acceptance", acceptanceForm(t, b), b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("standalone proposal acceptance returned %d", status)
	}
	prepareServiceOrderConfirmation(t, b)
	if err := b.svc.LinkOrderTerms(webapp.TermsSnapshot{Text: [2]string{fixtureTermsEN, fixtureTermsDA}}); err != nil {
		t.Fatal(err)
	}
	checkout, page := orderFormFields(t, b, "en")
	if strings.Contains(page, "data processing agreement") {
		t.Fatal("standalone checkout showed a processing agreement")
	}
	checkout.Set("collection", "invoice")
	if status, _, _ := b.request(http.MethodPost, path+"/orders", checkout, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("standalone order returned %d", status)
	}
}

func TestHostedOrderKeepsTheProcessingAgreementShownAtCheckout(t *testing.T) {
	for _, trial := range []struct {
		lang, firstTitle, nextTitle, nextText string
	}{
		{"en", "Data processing agreement, version fixture-1", "Data processing agreement, version fixture-2", "Second fictional processing agreement."},
		{"da", "Databehandleraftale, version fixture-1", "Databehandleraftale, version fixture-2", "Ny aftale til test."},
	} {
		t.Run(trial.lang, func(t *testing.T) {
			b := billingFixture(t)
			path := "/portal/requests/" + proposalRequestID
			stale, checkout := orderFormFields(t, b, trial.lang)
			stale.Set("collection", "invoice")
			schedule := fixtureProcessingSchedule.forLanguage(trial.lang)
			if !strings.Contains(checkout, trial.firstTitle) || !strings.Contains(checkout, schedule) {
				t.Fatal("checkout omitted the processing agreement version or project schedule")
			}
			englishTerms := fixtureTermsEN + "\n" + strings.Repeat("Fictional order terms.\n", 550)
			danishTerms := fixtureTermsDA + "\n" + strings.Repeat("Aftale til test.\n", 750)
			terms := checkoutFixtureTerms(englishTerms, danishTerms, false)
			terms.ProcessingAgreement = webapp.ProcessingAgreement{
				Version: "fixture-2", Text: [2]string{
					"Second fictional processing agreement.\n" + strings.Repeat("Processing clause for a test.\n", 900),
					"Ny aftale til test.\n" + strings.Repeat("Aftale til test.\n", 1300),
				},
			}
			if err := b.svc.LinkOrderTerms(terms); err != nil {
				t.Fatal(err)
			}
			if status, _, _ := b.request(http.MethodPost, path+"/orders", stale, b.site.URL); status != http.StatusConflict {
				t.Fatalf("order using the old processing agreement returned %d", status)
			}
			fresh, checkout := orderFormFields(t, b, trial.lang)
			fresh.Set("collection", "invoice")
			if !strings.Contains(checkout, trial.nextTitle) || !strings.Contains(checkout, trial.nextText) ||
				fresh.Get("terms_hash") == stale.Get("terms_hash") {
				t.Fatal("checkout did not show and bind the replacement agreement")
			}
			if status, _, _ := b.request(http.MethodPost, path+"/orders", fresh, b.site.URL); status != http.StatusSeeOther {
				t.Fatalf("hosted order with current terms returned %d", status)
			}
			if err := b.svc.LinkOrderTerms(webapp.TermsSnapshot{Text: terms.Text}); err != nil {
				t.Fatal(err)
			}
			if status, _, _ := b.request(http.MethodPost, path+"/orders", fresh, b.site.URL); status != http.StatusSeeOther {
				t.Fatalf("existing hosted order retry returned %d", status)
			}
			status, original, _ := b.request(http.MethodGet, path+"/agreement", nil, "")
			if status != http.StatusOK || !strings.Contains(original, trial.nextTitle) || !strings.Contains(original, trial.nextText) || !strings.Contains(original, schedule) {
				t.Fatalf("archived order confirmation did not preserve the agreed processing terms: %d", status)
			}
			var length int
			if err := b.pool.QueryRow(t.Context(), `SELECT char_length(body) FROM portal_mail_outbox WHERE kind='order-confirmation'`).Scan(&length); err != nil || length <= 32000 {
				t.Fatalf("the archived agreement did not exceed the former confirmation limit: %d, %v", length, err)
			}
		})
	}
}

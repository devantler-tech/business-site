package identity

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/numina"
)

// cardWithNumina is an accepted offer that only a card can pay, with an empty
// Numina company behind it.
func cardWithNumina(t *testing.T) (*browserFixture, *fakeStripe, *fakeNumina) {
	t.Helper()
	b, stripe := cardOrderWithoutCountryFixture(t, 375000, 12500)
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-card-billing"),
		[]any{true, true, true, true, true, true, false, true})
	provider, billing := newFakeNumina(t)
	b.svc.LinkBillingContactReader(billing.Numina)
	return b, stripe, provider
}

func saveBilling(t *testing.T, b *browserFixture, change url.Values) int {
	t.Helper()
	form := url.Values{"name": {"Fictional Client"}, "email": {"client@example.invalid"}, "company": {"Fictional Bakery ApS"}, "lang": {"en"},
		"country": {"DK"}, "cvr": {"12 34 56 78"}, "street": {"Example Street 1"}, "zip": {"1234"}, "city": {"Exampleby"}}
	for key, value := range change {
		form[key] = value
	}
	form.Set("csrf_token", b.csrf("/portal/contact?lang=en"))
	page := mustPage(t, b, "/portal/contact?lang=en")
	_, rest, _ := strings.Cut(page, `name="revision" value="`)
	revision, _, _ := strings.Cut(rest, `"`)
	form.Set("revision", revision)
	status, _, _ := b.request(http.MethodPost, "/portal/contact", form, b.site.URL)
	return status
}

func placeByCard(t *testing.T, b *browserFixture) int {
	t.Helper()
	form, _ := orderFormFields(t, b, "en")
	return postCardOrder(t, b, form)
}

func postCardOrder(t *testing.T, b *browserFixture, form url.Values) int {
	t.Helper()
	form.Set("collection", "card")
	status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/orders", form, b.site.URL)
	return status
}

func TestCardFirstOrderCreatesTheNuminaContact(t *testing.T) {
	b, stripe, provider := cardWithNumina(t)
	path := "/portal/requests/" + proposalRequestID + "?lang=en"
	if page := mustPage(t, b, path); strings.Contains(page, `name="collection" value="card"`) || !strings.Contains(page, "Add your billing details") {
		t.Fatal("checkout did not ask for the billing details first")
	}
	if status := saveBilling(t, b, nil); status != http.StatusSeeOther {
		t.Fatalf("saving billing details returned %d", status)
	}
	if page := mustPage(t, b, "/portal/contact?lang=en"); !strings.Contains(page, `name="cvr" value="12345678"`) || !strings.Contains(page, `value="DK" selected`) {
		t.Fatal("the saved billing details are not shown again")
	}
	if page := mustPage(t, b, path); !strings.Contains(page, `name="collection" value="card"`) {
		t.Fatal("card is not offered to a customer billed in Denmark")
	}
	if len(provider.contacts) != 0 {
		t.Fatal("viewing pages wrote to Numina")
	}
	if status := placeByCard(t, b); status != http.StatusSeeOther {
		t.Fatalf("the card order returned %d", status)
	}
	if len(provider.contacts) != 1 || len(stripe.sessions()) != 2 {
		t.Fatalf("the order left %d contacts and %d checkouts", len(provider.contacts), len(stripe.sessions()))
	}
	for id, contact := range provider.contacts {
		want := numina.Contact{ID: id, Name: "Fictional Bakery ApS", Email: "client@example.invalid", AttnPerson: "Fictional Client",
			CountryCode: "DK", CVR: 12345678, Street: "Example Street 1", Zip: "1234", City: "Exampleby"}
		if contact != want {
			t.Fatalf("the Numina contact is %+v", contact)
		}
		var linked string
		if err := b.pool.QueryRow(t.Context(), `SELECT contact_id FROM portal_numina_contacts WHERE client_id='private-client-key'`).Scan(&linked); err != nil || linked != id {
			t.Fatalf("the workspace is linked to %q: %v", linked, err)
		}
	}
}

func TestCardOrderLeavesAnUnsafeContactToTheOperator(t *testing.T) {
	existing := numina.Contact{ID: "existing", Name: "Someone Else", Email: "client@example.invalid", CountryCode: "DK"}
	for name, trial := range map[string]struct {
		billing url.Values
		contact numina.Contact
	}{
		"another country":                   {billing: url.Values{"country": {"other"}, "cvr": {""}}},
		"existing contact, unverified mail": {contact: existing},
		"CVR number belongs to another":     {contact: numina.Contact{ID: "existing", Name: "Same Company", Email: "other@example.invalid", CVR: 12345678}},
	} {
		t.Run(name, func(t *testing.T) {
			b, stripe, provider := cardWithNumina(t)
			if trial.contact.ID != "" {
				provider.contacts[trial.contact.ID] = trial.contact
			}
			// The order form was opened while the details still said Denmark.
			if status := saveBilling(t, b, nil); status != http.StatusSeeOther {
				t.Fatalf("saving billing details returned %d", status)
			}
			form, _ := orderFormFields(t, b, "en")
			if status := saveBilling(t, b, trial.billing); status != http.StatusSeeOther {
				t.Fatalf("saving billing details returned %d", status)
			}
			if status := postCardOrder(t, b, form); status != http.StatusForbidden {
				t.Fatalf("the card order returned %d, want 403", status)
			}
			assertNoOrderIntakeEffects(t, b)
			if len(stripe.sessions()) != 0 || provider.contactCreates != 0 || provider.contacts["existing"] != trial.contact {
				t.Fatal("a refused order changed Stripe or Numina")
			}
		})
	}
}

func TestCardVerifiedCustomerTakesOverTheirNuminaContact(t *testing.T) {
	b, _, provider := cardWithNumina(t)
	provider.contacts["existing"] = numina.Contact{ID: "existing", Name: "Old Name", Email: "client@example.invalid", CVR: 87654321}
	if status := saveBilling(t, b, nil); status != http.StatusSeeOther {
		t.Fatalf("saving billing details returned %d", status)
	}
	fixtureExec(t, migrationDB(t), `UPDATE portal_contacts SET email_verified=true,email_verified_at=now()`)
	if status := placeByCard(t, b); status != http.StatusSeeOther {
		t.Fatalf("the card order returned %d", status)
	}
	got := provider.contacts["existing"]
	if len(provider.contacts) != 1 || got.CountryCode != "DK" || got.City != "Exampleby" || got.Name != "Fictional Bakery ApS" || got.CVR != 87654321 {
		t.Fatalf("the existing contact became %+v", got)
	}
}

func TestInvoiceBillingNeedsNoOperatorStepInNumina(t *testing.T) {
	b := billingFixture(t)
	provider, billing := newFakeNumina(t)
	if status := saveBilling(t, b, nil); status != http.StatusSeeOther {
		t.Fatalf("saving billing details returned %d", status)
	}
	form, _ := orderFormFields(t, b, "en")
	form.Set("collection", "invoice")
	if status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/orders", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the invoice order returned %d", status)
	}
	if err := b.svc.SyncInvoiceBilling(t.Context(), billing); err != nil {
		t.Fatal(err)
	}
	if len(provider.contacts) != 1 || len(provider.invoices) != 1 {
		t.Fatalf("the first pass left %d contacts and %d invoices", len(provider.contacts), len(provider.invoices))
	}
	for _, invoice := range provider.invoices {
		if invoice.Status == "draft" {
			t.Fatal("the invoice still waits for the operator")
		}
	}
}

func TestContactBillingDetailsAreValidated(t *testing.T) {
	b, _, _ := cardWithNumina(t)
	for name, change := range map[string]url.Values{
		"no street":           {"street": {" "}},
		"long postal code":    {"zip": {"12345"}},
		"short CVR":           {"cvr": {"1234567"}},
		"CVR without company": {"company": {""}},
		"foreign CVR":         {"country": {"other"}},
		"unknown country":     {"country": {"SE"}},
	} {
		if status := saveBilling(t, b, change); status != http.StatusBadRequest {
			t.Errorf("%s was accepted: %d", name, status)
		}
	}
	if status := saveBilling(t, b, nil); status != http.StatusSeeOther {
		t.Fatalf("valid details returned %d", status)
	}
	// A form opened before the release has no billing fields and keeps the details.
	old := url.Values{}
	for _, key := range billingFields {
		old[key] = nil
	}
	if status := saveBilling(t, b, old); status != http.StatusSeeOther {
		t.Fatalf("a form without billing fields returned %d", status)
	}
	if page := mustPage(t, b, "/portal/contact?lang=en"); !strings.Contains(page, `value="Example Street 1"`) {
		t.Fatal("a form without billing fields erased the saved details")
	}
}

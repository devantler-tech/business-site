package identity

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/numina"
)

type fixtureBillingContact struct {
	country string
	id      string
	err     error
}

func linkFixtureBillingContact(t *testing.T, b *browserFixture, workspace string) {
	t.Helper()
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_numina_contacts(client_id,contact_id)
VALUES($1,'fixture-card-customer')`, workspace); err != nil {
		t.Fatal(err)
	}
	b.svc.LinkBillingContactReader(fixtureBillingContact{country: "DK"})
}

func (c fixtureBillingContact) GetContact(_ context.Context, id string) (numina.Contact, error) {
	if id != "fixture-card-customer" {
		return numina.Contact{}, errors.New("unexpected fixture contact")
	}
	if c.id != "" {
		id = c.id
	}
	return numina.Contact{ID: id, CountryCode: c.country}, c.err
}

func TestCardWithoutCountryConfirmationLeavesInvoiceAvailable(t *testing.T) {
	for _, lang := range []string{"en", "da"} {
		t.Run(lang, func(t *testing.T) {
			b, stripe := cardOrderWithoutCountryFixture(t, 375000, 12500)
			b.svc.LinkBillingContactReader(fixtureBillingContact{country: "DK"})
			// A real country confirmation exists, but for another workspace.
			if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_numina_contacts(client_id,contact_id)
VALUES('other-workspace','fixture-card-customer')`); err != nil {
				t.Fatal(err)
			}
			path := "/portal/requests/" + proposalRequestID
			form, page := orderFormFields(t, b, lang)
			notice := "You can pay by invoice."
			if lang == "da" {
				notice = "Du kan betale med faktura."
			}
			if !strings.Contains(page, `name="collection" value="invoice"`) || strings.Contains(page, `name="collection" value="card"`) || !strings.Contains(page, notice) {
				t.Error("checkout did not offer just an invoice and explain the choice")
			}
			form.Set("collection", "card")
			if status, _, _ := b.request(http.MethodPost, path+"/orders", form, b.site.URL); status != http.StatusForbidden {
				t.Fatalf("order by card with no confirmed country returned %d, want 403", status)
			}
			assertNoOrderIntakeEffects(t, b)
			if len(stripe.sessions()) != 0 {
				t.Fatal("an unconfirmed customer's order created a Stripe session")
			}
			form.Set("collection", "invoice")
			if status, _, _ := b.request(http.MethodPost, path+"/orders", form, b.site.URL); status != http.StatusSeeOther {
				t.Fatalf("invoice fallback was refused: %d", status)
			}
		})
	}
}

func TestCardCountryMustStillBeConfirmedWhenPlacingAnOrder(t *testing.T) {
	for _, trial := range []struct {
		name string
		stop BillingContactReader
	}{
		{"another country", fixtureBillingContact{country: "SE"}},
		{"country is missing", fixtureBillingContact{}},
		{"lookup unavailable", fixtureBillingContact{country: "DK", err: errors.New("fixture unavailable")}},
		{"provider absent", nil},
		{"wrong contact returned", fixtureBillingContact{country: "DK", id: "another-fixture-contact"}},
	} {
		t.Run(trial.name, func(t *testing.T) {
			b, stripe := cardOrderFixture(t, 375000, 12500)
			form, page := orderFormFields(t, b, "en")
			if !strings.Contains(page, `name="collection" value="card"`) {
				t.Fatal("a confirmed Danish workspace could not choose card")
			}
			b.svc.LinkBillingContactReader(trial.stop)
			form.Set("collection", "card")
			path := "/portal/requests/" + proposalRequestID
			if status, _, _ := b.request(http.MethodPost, path+"/orders", form, b.site.URL); status != http.StatusForbidden {
				t.Fatalf("stale card form returned %d, want 403", status)
			}
			assertNoOrderIntakeEffects(t, b)
			if len(stripe.sessions()) != 0 {
				t.Fatal("stale eligibility reached Stripe")
			}
		})
	}
}

func TestCardFirstOrderUsesTheOperatorLinkedBillingContact(t *testing.T) {
	b, stripe := cardOrderWithoutCountryFixture(t, 375000, 0)
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-card-billing"),
		[]any{true, true, true, true, true, true, false, true})
	provider, billing := newFakeNumina(t)
	provider.contacts["danish-fixture"] = numina.Contact{ID: "danish-fixture", Name: "Fictional Client", Email: "client@example.invalid", CountryCode: "DK"}
	b.svc.LinkBillingContactReader(billing.Numina)

	path := "/portal/requests/" + proposalRequestID
	workspacePage := "/portal/operator/customers?lang=en&workspace=private-client-key"
	link := "/portal/operator/customers/billing-contact?lang=en&focus=workspace"
	form := url.Values{"workspace": {"private-client-key"}, "billing_email": {"client@example.invalid"}}
	if page := mustPage(t, b, path); strings.Contains(page, `name="collection" value="card"`) {
		t.Fatal("a provider record alone offered card before the operator linked it")
	}
	form.Set("csrf_token", b.csrf("/portal/"))
	if status, _, _ := b.request(http.MethodPost, link, form, b.site.URL); status != http.StatusForbidden {
		t.Fatalf("a customer could submit the operator billing link: %d", status)
	}
	b.signOut()
	b.as("card-operator")
	b.finish(b.start())
	if page := mustPage(t, b, workspacePage); !strings.Contains(page, `name="billing_email"`) {
		t.Error("workspace settings have no way to link an existing billing contact")
	}
	form.Set("csrf_token", b.csrf(workspacePage))
	form.Set("billing_email", "stale@example.invalid")
	if status, _ := managementNativeRequest(b, link, form); status != http.StatusBadRequest {
		t.Fatalf("the link accepted a stale workspace email: %d", status)
	}
	form.Set("billing_email", "client@example.invalid")
	provider.mu.Lock()
	provider.contacts["ambiguous-fixture"] = numina.Contact{ID: "ambiguous-fixture", Name: "Other Contact", Email: "CLIENT@example.invalid", CountryCode: "SE"}
	provider.mu.Unlock()
	if status, _ := managementNativeRequest(b, link, form); status != http.StatusBadRequest {
		t.Fatalf("the link selected one of two contacts with the same email: %d", status)
	}
	provider.mu.Lock()
	delete(provider.contacts, "ambiguous-fixture")
	provider.mu.Unlock()
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_numina_contacts(client_id,contact_id)
VALUES('other-workspace','danish-fixture')`); err != nil {
		t.Fatal(err)
	}
	if status, _ := managementNativeRequest(b, link, form); status != http.StatusBadRequest {
		t.Fatalf("the link could reuse another workspace's contact: %d", status)
	}
	provider.mu.Lock()
	delete(provider.contacts, "danish-fixture")
	provider.contacts["new-danish-fixture"] = numina.Contact{ID: "new-danish-fixture", Name: "Fictional Client", Email: "client@example.invalid", CountryCode: "DK"}
	provider.mu.Unlock()
	if status, headers := managementNativeRequest(b, link, form); status != http.StatusSeeOther || headers.Get("Location") != workspacePage {
		t.Fatalf("linking a contact before the first order returned %d", status)
	}
	if status, _ := managementNativeRequest(b, link, form); status != http.StatusSeeOther {
		t.Fatalf("retrying the same link returned %d", status)
	}
	if page := mustPage(t, b, workspacePage); !strings.Contains(page, "Contact linked.") ||
		strings.Contains(page, "new-danish-fixture") || strings.Contains(page, `name="billing_email"`) {
		t.Fatal("the workspace did not show a linked contact without exposing the provider identifier")
	}
	var auditEntries int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_operator_audit
WHERE action='workspaces.billing-contact.link' AND outcome='allowed' AND target='private-client-key'`).Scan(&auditEntries); err != nil || auditEntries != 2 {
		t.Fatalf("billing contact link and retry left %d allowed audit entries: %v", auditEntries, err)
	}
	assertNoOrderIntakeEffects(t, b)

	b.signOut()
	b.as("card-client")
	b.finish(b.start())
	order, page := orderFormFields(t, b, "en")
	if !strings.Contains(page, `name="collection" value="card"`) || strings.Contains(page, `name="collection" value="invoice"`) {
		t.Fatal("the first confirmed Danish order did not offer card with invoicing disabled")
	}
	order.Set("collection", "card")
	if status, _, _ := b.request(http.MethodPost, path+"/orders", order, b.site.URL); status != http.StatusSeeOther || len(stripe.sessions()) != 1 {
		t.Fatalf("the first card order did not create its one checkout: %d", status)
	}
}

func TestCardCountryIsRecheckedBeforeCreatingAReplacementCheckout(t *testing.T) {
	b, stripe := cardOrderFixture(t, 375000, 0)
	placeCardOrder(t, b)
	b.svc.LinkBillingContactReader(fixtureBillingContact{country: "SE"})
	if page := receipt(t, b, "en"); strings.Contains(page, "checkout.stripe.invalid") || !strings.Contains(page, "requires Denmark to be confirmed as your billing country") {
		t.Fatal("the receipt exposed an open payment link after the country changed")
	}
	session := map[string]any{"id": "cs_test_1", "mode": "payment"}
	if status := sendEvent(t, b, "evt_country_expiry", "checkout.session.expired", session, webhookSecret); status != http.StatusOK {
		t.Fatalf("expiry of the existing session returned %d", status)
	}
	if page := receipt(t, b, "en"); strings.Contains(page, "Start card payment") || !strings.Contains(page, "requires Denmark to be confirmed as your billing country") {
		t.Fatal("the receipt offered a restart during the billing country hold")
	}
	order := orderID(t, b)
	if err := b.svc.ensureCheckouts(t.Context(), order, b.site.URL+"/portal", "en"); !errors.Is(err, ErrDenied) || len(stripe.sessions()) != 1 {
		t.Fatalf("a new Stripe session was possible after the country changed: %v", err)
	}
	b.svc.LinkBillingContactReader(fixtureBillingContact{country: "DK"})
	if err := b.svc.ensureCheckouts(t.Context(), order, b.site.URL+"/portal", "en"); err != nil || len(stripe.sessions()) != 2 {
		t.Fatalf("the existing order could not resume after confirmation: %v", err)
	}
}

// A Numina key of the right company that can read contacts but not book
// invoices withholds the invoice path, yet the runtime still links it for the
// card path's country check, so a card order goes through.
func TestCardCountryCheckWorksWhileInvoiceBillingIsWithheld(t *testing.T) {
	b, stripe := cardOrderFixture(t, 375000, 0)
	b.svc.WithholdInvoiceBilling()
	form, page := orderFormFields(t, b, "en")
	if strings.Contains(page, `value="invoice"`) || !strings.Contains(page, `<input type="hidden" name="collection" value="card">`) {
		t.Fatal("checkout did not offer just the card path while invoices are withheld")
	}
	form.Set("collection", "card")
	if status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/orders", form, b.site.URL); status != http.StatusSeeOther || len(stripe.sessions()) != 1 {
		t.Fatalf("the card order returned %d with %d checkouts, want 303 and one", status, len(stripe.sessions()))
	}
}

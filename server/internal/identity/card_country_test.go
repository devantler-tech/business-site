package identity

import (
	"context"
	"errors"
	"net/http"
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
	order := orderID(t, b)
	if err := b.svc.ensureCheckouts(t.Context(), order, b.site.URL+"/portal", "en"); !errors.Is(err, ErrDenied) || len(stripe.sessions()) != 1 {
		t.Fatalf("a new Stripe session was possible after the country changed: %v", err)
	}
	b.svc.LinkBillingContactReader(fixtureBillingContact{country: "DK"})
	if err := b.svc.ensureCheckouts(t.Context(), order, b.site.URL+"/portal", "en"); err != nil || len(stripe.sessions()) != 2 {
		t.Fatalf("the existing order could not resume after confirmation: %v", err)
	}
}

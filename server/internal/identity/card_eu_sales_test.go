package identity

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/numina"
	"github.com/devantler-tech/business-site/server/internal/vies"
)

// fixtureVATRegister stands in for VIES.
type fixtureVATRegister struct {
	invalid bool
	err     error
	asked   []string
}

func (v *fixtureVATRegister) Check(_ context.Context, number string) (vies.Result, error) {
	v.asked = append(v.asked, number)
	return vies.Result{Valid: !v.invalid, Name: "Fictional GmbH", Reference: "WAPI-FIXTURE"}, v.err
}

var (
	germanCompany = url.Values{"country": {"DE"}, "cvr": {""}, "vat_number": {"123 456.789"}, "street": {"Beispielweg 1"}, "zip": {"10115"}, "city": {"Berlin"}, "company": {"Fictional GmbH"}}
	germanPrivate = url.Values{"country": {"DE"}, "cvr": {""}, "vat_number": {""}, "street": {"Beispielweg 1"}, "zip": {"10115"}, "city": {"Berlin"}, "company": {""}}
)

func euFlags(t *testing.T, b *browserFixture, eu any) {
	t.Helper()
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-card-billing", "portal-eu-sales"),
		[]any{true, true, true, true, true, true, true, true, eu})
}

// euOrderFixture is an accepted offer of 3750 DKK and 125 DKK a month including VAT.
func euOrderFixture(t *testing.T) (*browserFixture, *fakeStripe, *fakeNumina, *fixtureVATRegister) {
	t.Helper()
	b, stripe, provider := cardWithNumina(t)
	register := &fixtureVATRegister{}
	if err := b.svc.EnableEUSales(register); err != nil {
		t.Fatal(err)
	}
	euFlags(t, b, true)
	return b, stripe, provider, register
}

func euOrderForm(t *testing.T, b *browserFixture, lang string) (url.Values, string) {
	t.Helper()
	form, page := orderFormFields(t, b, lang)
	if _, rest, found := strings.Cut(page, `name="vat" value="`); found {
		value, _, _ := strings.Cut(rest, `"`)
		form.Set("vat", value)
	}
	return form, page
}

func mustSaveBilling(t *testing.T, b *browserFixture, change url.Values) {
	t.Helper()
	if status := saveBilling(t, b, change); status != http.StatusSeeOther {
		t.Fatalf("saving billing details returned %d", status)
	}
}

func TestCardEUCompanyPaysWithoutVAT(t *testing.T) {
	b, stripe, provider, register := euOrderFixture(t)
	mustSaveBilling(t, b, germanCompany)
	form, page := euOrderForm(t, b, "en")
	for _, want := range []string{"3000 DKK", "100 DKK", "Reverse charge", "DE123456789", `name="collection" value="card"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the order page lacks %q", want)
		}
	}
	if strings.Contains(page, `name="collection" value="invoice"`) || form.Get("vat") != "eu-reverse:DE:DE123456789" {
		t.Fatalf("the order page offers an invoice or lost the treatment: %q", form.Get("vat"))
	}
	if status := postCardOrder(t, b, form); status != http.StatusSeeOther {
		t.Fatalf("the order returned %d", status)
	}
	// Sending the same form again returns the same order.
	if status := postCardOrder(t, b, form); status != http.StatusSeeOther {
		t.Fatalf("the repeated order returned %d", status)
	}
	if len(register.asked) != 1 || register.asked[0] != "DE123456789" {
		t.Fatalf("VIES was asked %v", register.asked)
	}
	var order, treatment, number, name, reference string
	var oneTime, monthly int64
	if err := b.pool.QueryRow(t.Context(), `SELECT id,one_time_minor,monthly_minor,vat_treatment,vat_number,vat_name,vat_check_reference FROM portal_orders WHERE vat_checked_at IS NOT NULL`).
		Scan(&order, &oneTime, &monthly, &treatment, &number, &name, &reference); err != nil {
		t.Fatal(err)
	}
	if oneTime != 300000 || monthly != 10000 || treatment != "eu-reverse" || number != "DE123456789" || name != "Fictional GmbH" || reference != "WAPI-FIXTURE" {
		t.Fatalf("the order records %d %d %s %s %s %s", oneTime, monthly, treatment, number, name, reference)
	}
	sessions := stripe.sessions()
	if len(sessions) != 2 || len(stripe.customers) != 1 || stripe.taxReads != 0 {
		t.Fatalf("%d checkouts, %d customers and %d tax rate reads", len(sessions), len(stripe.customers), stripe.taxReads)
	}
	customer := stripe.customers[0]
	if customer.Get("tax_exempt") != "reverse" || customer.Get("tax_id_data[0][value]") != "DE123456789" || customer.Get("name") != "Fictional GmbH" || customer.Get("address[country]") != "DE" {
		t.Fatalf("the Stripe customer is %v", customer)
	}
	for _, session := range sessions {
		if session.Get("customer") != "cus_test_1" || session.Has("line_items[0][tax_rates][0]") || session.Has("customer_email") || session.Has("tax_id_collection[enabled]") {
			t.Fatalf("a reverse charge checkout is %v", session)
		}
	}
	if got := sessions[0].Get("line_items[0][price_data][unit_amount]"); got != "300000" {
		t.Fatalf("the one-time checkout charges %s", got)
	}
	for id, contact := range provider.contacts {
		if want := (numina.Contact{ID: id, Name: "Fictional GmbH", Email: "client@example.invalid", AttnPerson: "Fictional Client", CountryCode: "DE",
			VATNumber: "DE123456789", Street: "Beispielweg 1", Zip: "10115", City: "Berlin", CustomerNumber: customerNumber("private-client-key")}); contact != want {
			t.Fatalf("the Numina contact is %+v", contact)
		}
	}
	if len(provider.contacts) != 1 {
		t.Fatalf("%d Numina contacts", len(provider.contacts))
	}
	// The payment is booked without VAT.
	tx, err := b.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(t.Context())) }()
	if err := settleCardCharge(t.Context(), tx, saleVAT{Treatment: vatEUReverse}, order, "acceptance", "cs_test_1", 300000, 300000, "dkk"); err != nil {
		t.Fatal(err)
	}
	var net, vat int64
	if err := tx.QueryRow(t.Context(), `SELECT net_minor,vat_minor FROM portal_order_charges WHERE order_id=$1`, order).Scan(&net, &vat); err != nil || net != 300000 || vat != 0 {
		t.Fatalf("the charge has net %d and VAT %d: %v", net, vat, err)
	}
}

func TestCardEUPrivateCustomerPaysDanishVAT(t *testing.T) {
	b, stripe, _, register := euOrderFixture(t)
	mustSaveBilling(t, b, germanPrivate)
	form, page := euOrderForm(t, b, "en")
	if !strings.Contains(page, "3750 DKK") || form.Get("vat") != "eu-private:DE" {
		t.Fatalf("a private customer's order page is wrong: %q", form.Get("vat"))
	}
	if status := postCardOrder(t, b, form); status != http.StatusSeeOther {
		t.Fatalf("the order returned %d", status)
	}
	sessions := stripe.sessions()
	if len(sessions) != 2 || len(stripe.customers) != 0 || len(register.asked) != 0 {
		t.Fatalf("%d checkouts, %d customers, VIES asked %v", len(sessions), len(stripe.customers), register.asked)
	}
	for _, session := range sessions {
		if session.Get("line_items[0][tax_rates][0]") != "txr_moms25" || session.Has("tax_id_collection[enabled]") {
			t.Fatalf("a private EU checkout is %v", session)
		}
	}
}

func TestCardEUPrivateSalesStopAtTheYearlyLimit(t *testing.T) {
	b, stripe, _, _ := euOrderFixture(t)
	mustSaveBilling(t, b, germanPrivate)
	for _, trial := range []struct {
		oneTime, monthly int64
		want             error
	}{
		{euPrivateLimitMinor * 125 / 100, 0, nil},
		{euPrivateLimitMinor*125/100 + 200, 0, errVATLimit},
		{0, euPrivateLimitMinor*125/1200 + 200, errVATLimit},
	} {
		if err := euPrivateRoom(t.Context(), b.pool, trial.oneTime, trial.monthly); !errors.Is(err, trial.want) {
			t.Errorf("room for %d and %d a month: %v, want %v", trial.oneTime, trial.monthly, err, trial.want)
		}
	}
	form, _ := euOrderForm(t, b, "en")
	if status := postCardOrder(t, b, form); status != http.StatusSeeOther || len(stripe.sessions()) != 2 {
		t.Fatalf("an order under the limit returned %d", status)
	}
	// The placed order counts: 3750 once and twelve times 125, including VAT.
	left := int64(euPrivateLimitMinor*125/100 - 375000 - 12*12500)
	if err := euPrivateRoom(t.Context(), b.pool, left, 0); err != nil {
		t.Errorf("the exact room left is refused: %v", err)
	}
	if err := euPrivateRoom(t.Context(), b.pool, left+200, 0); !errors.Is(err, errVATLimit) {
		t.Errorf("a placed order does not count: %v", err)
	}
}

func TestCardEUSalesAreRefusedWithoutEveryCondition(t *testing.T) {
	for name, trial := range map[string]struct {
		flag     any
		register fixtureVATRegister
		notice   string
	}{
		"flag is off":        {flag: false},
		"flag is missing":    {flag: nil},
		"flag has no answer": {flag: "yes"},
		"invalid number":     {flag: true, register: fixtureVATRegister{invalid: true}, notice: "is not valid in the EU VAT register"},
		"VIES is down":       {flag: true, register: fixtureVATRegister{err: vies.ErrUnavailable}, notice: "is not answering right now"},
	} {
		t.Run(name, func(t *testing.T) {
			b, stripe, provider, _ := euOrderFixture(t)
			mustSaveBilling(t, b, germanCompany)
			form, _ := euOrderForm(t, b, "en")
			if err := b.svc.EnableEUSales(&trial.register); err != nil {
				t.Fatal(err)
			}
			euFlags(t, b, trial.flag)
			page := mustPage(t, b, "/portal/requests/"+proposalRequestID+"?lang=en")
			if strings.Contains(page, `name="collection" value="card"`) || !strings.Contains(page, trial.notice) {
				t.Error("the order page offers the payment or does not say why not")
			}
			for _, collection := range []string{"card", "invoice"} {
				form.Set("collection", collection)
				if status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/orders", form, b.site.URL); status != http.StatusSeeOther && status != http.StatusForbidden {
					t.Errorf("the %s order returned %d", collection, status)
				}
			}
			assertNoOrderIntakeEffects(t, b)
			if len(stripe.sessions()) != 0 || len(stripe.customers) != 0 || len(provider.contacts) != 0 {
				t.Fatal("a refused order changed Stripe or Numina")
			}
		})
	}
}

// The customer orders only at the VAT treatment and prices they were shown.
func TestCardEUOrderFollowsTheShownTreatment(t *testing.T) {
	b, stripe, _, _ := euOrderFixture(t)
	mustSaveBilling(t, b, nil)
	danish, _ := euOrderForm(t, b, "en")
	mustSaveBilling(t, b, germanCompany)
	company, _ := euOrderForm(t, b, "en")
	refuse := func(name string, form url.Values) {
		t.Helper()
		form.Set("collection", "card")
		status, _, response := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/orders", form, b.site.URL)
		if status != http.StatusSeeOther || !strings.Contains(response.Get("Location"), "vat=changed") {
			t.Errorf("%s returned %d %s", name, status, response.Get("Location"))
		}
		assertNoOrderIntakeEffects(t, b)
	}
	refuse("a Danish form for a German company", danish)
	mustSaveBilling(t, b, germanPrivate)
	refuse("a company's form for a private customer", company)
	mustSaveBilling(t, b, nil)
	refuse("a German company's form for a Danish customer", company)
	if len(stripe.sessions()) != 0 {
		t.Fatal("a refused order reached Stripe")
	}
	if page := mustPage(t, b, "/portal/requests/"+proposalRequestID+"?lang=en&vat=changed"); !strings.Contains(page, "Your order was not placed.") {
		t.Error("the page does not say that the order was not placed")
	}
}

func TestContactEUBillingDetails(t *testing.T) {
	b, _, _, _ := euOrderFixture(t)
	changed := func(change url.Values) url.Values {
		form := url.Values{}
		for _, values := range []url.Values{germanCompany, change} {
			for key, value := range values {
				form[key] = value
			}
		}
		return form
	}
	for name, change := range map[string]url.Values{
		"no street":                  {"street": {""}},
		"number of another country":  {"vat_number": {"FR12345678901!"}},
		"number without company":     {"company": {""}},
		"CVR number outside Denmark": {"cvr": {"12345678"}},
		"country outside the list":   {"country": {"GB"}},
		"number in Denmark":          {"country": {"DK"}, "zip": {"1234"}},
	} {
		if status := saveBilling(t, b, changed(change)); status != http.StatusBadRequest {
			t.Errorf("%s was accepted: %d", name, status)
		}
	}
	for typed, want := range map[string]string{"gr 123456789": "EL123456789", "EL-123456789": "EL123456789", "123456789": "EL123456789"} {
		mustSaveBilling(t, b, changed(url.Values{"country": {"GR"}, "vat_number": {typed}}))
		if page := mustPage(t, b, "/portal/contact?lang=en"); !strings.Contains(page, `value="`+want+`"`) || !strings.Contains(page, `value="GR" selected`) {
			t.Errorf("%q was not saved as %s", typed, want)
		}
	}
	// Turned off, the form keeps a saved EU country and offers no other.
	euFlags(t, b, false)
	page := mustPage(t, b, "/portal/contact?lang=da")
	if !strings.Contains(page, `value="GR" selected>Grækenland`) || strings.Contains(page, `value="DE"`) {
		t.Error("the contact form offers EU countries while EU sales are off")
	}
}

func TestCardVATAmountsMustStayWholeKroner(t *testing.T) {
	good, bad := int64(500), int64(100)
	if !withoutVAT(&good) || good != 400 {
		t.Errorf("5 DKK without VAT is %d", good)
	}
	if withoutVAT(&bad) || bad != 100 {
		t.Errorf("1 DKK was accepted as %d", bad)
	}
	if len(euCountries) != 26 {
		t.Errorf("%d other EU countries", len(euCountries))
	}
}

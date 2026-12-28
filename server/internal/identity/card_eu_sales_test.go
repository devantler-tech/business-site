// cspell:words Betalingsmåder
package identity

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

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

func euOrderFixtureWithContacts(t *testing.T, contacts []numina.Contact) *browserFixture {
	t.Helper()
	b, _, provider, _ := euOrderFixture(t)
	for _, contact := range contacts {
		provider.contacts[contact.ID] = contact
	}
	return b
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
	for _, want := range []string{"3,000 DKK", "100 DKK", "Reverse charge", "DE123456789", `name="collection" value="card"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the order page lacks %q", want)
		}
	}
	if strings.Contains(page, "All prices include VAT.") {
		t.Error("prices without VAT are called VAT-inclusive")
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
	var confirmation string
	if err := b.pool.QueryRow(t.Context(), `SELECT body FROM portal_mail_outbox WHERE order_id=$1 AND kind='order-confirmation'`, order).Scan(&confirmation); err != nil || strings.Contains(confirmation, " DKK including VAT") {
		t.Fatalf("the reverse charge order confirmation claims VAT in its prices: %v", err)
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
	// The signed payment is booked without VAT.
	if status := sendEvent(t, b, "evt_eu", "checkout.session.completed", map[string]any{"id": "cs_test_1", "mode": "payment", "payment_status": "paid", "amount_total": 300000, "currency": "dkk"}, webhookSecret); status != http.StatusOK {
		t.Fatalf("the payment event returned %d", status)
	}
	var net, vat int64
	if err := b.pool.QueryRow(t.Context(), `SELECT net_minor,vat_minor FROM portal_order_charges WHERE order_id=$1`, order).Scan(&net, &vat); err != nil || net != 300000 || vat != 0 {
		t.Fatalf("the charge has net %d and VAT %d: %v", net, vat, err)
	}
}

func TestCardEUPrivateCustomerPaysDanishVAT(t *testing.T) {
	b, stripe, _, register := euOrderFixture(t)
	mustSaveBilling(t, b, germanPrivate)
	form, page := euOrderForm(t, b, "en")
	if !strings.Contains(page, "3,750 DKK") || form.Get("vat") != "eu-private:DE" {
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
	assertEURoomLeft(t, b, left)
}

// assertEURoomLeft checks that one more one-time price fits exactly when it is at most left.
func assertEURoomLeft(t *testing.T, b *browserFixture, left int64) {
	t.Helper()
	if err := euPrivateRoom(t.Context(), b.pool, left, 0); err != nil {
		t.Errorf("the exact room left is refused: %v", err)
	}
	if err := euPrivateRoom(t.Context(), b.pool, left+200, 0); !errors.Is(err, errVATLimit) {
		t.Errorf("more than the room left is accepted: %v", err)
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

func placedPrivateOrder(t *testing.T) *browserFixture {
	t.Helper()
	b, _, _, _ := euOrderFixture(t)
	mustSaveBilling(t, b, germanPrivate)
	form, _ := euOrderForm(t, b, "en")
	if status := postCardOrder(t, b, form); status != http.StatusSeeOther {
		t.Fatalf("the order returned %d", status)
	}
	return b
}

// An old one-time price counts while it can still be paid and for a year after its payment.
func TestCardEUPrivateSalesCountLateOneTimePayments(t *testing.T) {
	b := placedPrivateOrder(t)
	owner := migrationDB(t)
	fixtureExec(t, owner, `UPDATE portal_orders SET placed_at=now()-interval '3 years',early_start_at=now()-interval '3 years'`)
	free := int64(euPrivateLimitMinor*125/100 - 12*12500)
	assertEURoomLeft(t, b, free-375000)
	for _, trial := range []struct {
		settled string
		left    int64
	}{{"1 month", free - 375000}, {"2 years", free}} {
		fixtureExec(t, owner, `INSERT INTO portal_order_charges(order_id,period,identity,gross_minor,net_minor,vat_minor,state,provider_ref,settled_at)
 SELECT id,'acceptance','portal-'||id||'-acceptance',375000,300000,75000,'settled','fixture',now()-interval '`+trial.settled+`' FROM portal_orders
 ON CONFLICT (order_id,period) DO UPDATE SET state='settled',provider_ref='fixture',settled_at=excluded.settled_at`)
		assertEURoomLeft(t, b, trial.left)
	}
}

// A quote withdrawn after the form was opened leaves nothing in Numina.
func TestCardEUOrderOfAWithdrawnQuote(t *testing.T) {
	b, stripe, provider, _ := euOrderFixture(t)
	mustSaveBilling(t, b, germanCompany)
	form, _ := euOrderForm(t, b, "en")
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_proposal_visibility(request_id,client_id,event,expected_event,proposal_version,expected_proposal,action,submission_key,operator_issuer,operator_subject)
 SELECT request_id,client_id,event+1,event,proposal_version,expected_proposal,'withdraw',repeat('W',26),operator_issuer,operator_subject
 FROM portal_proposal_visibility ORDER BY event DESC LIMIT 1`)
	if status := postCardOrder(t, b, form); status != http.StatusConflict {
		t.Fatalf("the order returned %d", status)
	}
	if len(provider.contacts) != 0 || len(stripe.sessions()) != 0 {
		t.Fatal("an order of a withdrawn quote reached Numina or Stripe")
	}
}

// An order that is refused after the form was opened leaves nothing in Numina.
func TestCardEURefusedOrderLeavesNoContact(t *testing.T) {
	for name, refuse := range map[string]func(*testing.T, *browserFixture){
		"intake is paused": func(t *testing.T, b *browserFixture) {
			setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-card-billing", "portal-eu-sales", "portal-order-intake-paused"),
				[]any{true, true, true, true, true, true, true, true, true, true})
		},
		"another order took the yearly room": func(t *testing.T, _ *browserFixture) {
			owner := migrationDB(t)
			// The other customer's request and quote don't matter here, so the order comes without them.
			fixtureExec(t, owner, `ALTER TABLE portal_orders DROP CONSTRAINT portal_orders_acceptance_id_fkey,
  DROP CONSTRAINT portal_orders_request_id_client_id_fkey, DISABLE TRIGGER portal_service_order`)
			fixtureExec(t, owner, `INSERT INTO portal_orders(id,request_id,client_id,acceptance_id,client_issuer,client_subject,collection,one_time_minor,monthly_minor,monthly_from,vat_treatment,vat_country)
 VALUES(repeat('E',26),repeat('E',26),'other-client',repeat('E',26),'https://fixture.invalid','other','card',8750000,0,'2027-01-01','eu-private','DE')`)
			fixtureExec(t, owner, `ALTER TABLE portal_orders ENABLE TRIGGER portal_service_order,
  ADD CONSTRAINT portal_orders_acceptance_id_fkey FOREIGN KEY(acceptance_id) REFERENCES portal_proposal_acceptances(id) NOT VALID,
  ADD CONSTRAINT portal_orders_request_id_client_id_fkey FOREIGN KEY(request_id,client_id) REFERENCES portal_requests(id,client_id) NOT VALID`)
			t.Cleanup(func() {
				for _, statement := range []string{`DELETE FROM portal_orders WHERE client_id='other-client'`,
					`ALTER TABLE portal_orders VALIDATE CONSTRAINT portal_orders_acceptance_id_fkey, VALIDATE CONSTRAINT portal_orders_request_id_client_id_fkey`} {
					if _, err := owner.Exec(context.Background(), statement); err != nil {
						t.Error(err)
					}
				}
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			b, stripe, provider, _ := euOrderFixture(t)
			mustSaveBilling(t, b, germanPrivate)
			form, _ := euOrderForm(t, b, "en")
			refuse(t, b)
			if status := postCardOrder(t, b, form); status < 400 && status != http.StatusSeeOther {
				t.Fatalf("the order returned %d", status)
			}
			var placed int
			if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_orders WHERE client_id<>'other-client'`).Scan(&placed); err != nil || placed != 0 {
				t.Fatalf("%d orders were placed: %v", placed, err)
			}
			if len(provider.contacts) != 0 || len(stripe.sessions()) != 0 {
				t.Fatal("a refused order reached Numina or Stripe")
			}
		})
	}
}

// While EU sales are off, a saved country stays, but nobody can choose a new one.
func TestContactEUCountryNeedsEUSales(t *testing.T) {
	b, _, _, _ := euOrderFixture(t)
	mustSaveBilling(t, b, germanCompany)
	euFlags(t, b, false)
	mustSaveBilling(t, b, germanCompany)
	mustSaveBilling(t, b, nil)
	if status := saveBilling(t, b, germanCompany); status != http.StatusBadRequest {
		t.Fatalf("a new country was saved while EU sales were off: %d", status)
	}
}

// The customer orders only at the VAT treatment and prices they were shown.
func TestCardEUOrderFollowsTheShownTreatment(t *testing.T) {
	b, stripe, provider, _ := euOrderFixture(t)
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
	if len(stripe.sessions()) != 0 || len(provider.contacts) != 0 {
		t.Fatal("a refused order reached Stripe or Numina")
	}
	if page := mustPage(t, b, "/portal/requests/"+proposalRequestID+"?lang=en&vat=changed"); !strings.Contains(page, "Your order was not placed.") {
		t.Error("the page does not say that the order was not placed")
	}
}

// Pace is sold to customers in Denmark only, also with an order.
func TestCardEUOrderTakesNoPace(t *testing.T) {
	offer, _ := findAddon("pace-slow")
	pace := orderAddon{ID: offer.ID, Quantity: 1, UnitMinor: offer.Price * 100}.Value()
	b, stripe, provider, _ := euOrderFixture(t)
	path := "/portal/requests/" + proposalRequestID + "?lang=en&addon=pace-slow"
	mustSaveBilling(t, b, nil)
	if page := mustPage(t, b, path); !strings.Contains(page, `value="`+pace) {
		t.Fatal("the page does not offer Pace to a Danish customer")
	}
	for _, details := range []url.Values{germanCompany, germanPrivate} {
		mustSaveBilling(t, b, details)
		if page := mustPage(t, b, path); strings.Contains(page, `value="pace-slow`) || strings.Contains(page, "pace_early_start") {
			t.Error("the page offers Pace to a customer abroad")
		}
		form, _ := euOrderForm(t, b, "en")
		form.Set("addon", pace)
		form.Set("pace_early_start", "yes")
		if status := postCardOrder(t, b, form); status != http.StatusForbidden {
			t.Errorf("an order from abroad with Pace returned %d", status)
		}
		assertNoOrderIntakeEffects(t, b)
	}
	if len(stripe.sessions()) != 0 || len(provider.contacts) != 0 {
		t.Fatal("a refused order reached Stripe or Numina")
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
		"number of another country":  {"vat_number": {"ATU12345678"}},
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

// euFailedPaymentFixture is a German company's order whose one-time payment failed.
func euFailedPaymentFixture(t *testing.T) (*browserFixture, *fakeStripe) {
	t.Helper()
	b, stripe, _, _ := euOrderFixture(t)
	mustSaveBilling(t, b, germanCompany)
	form, _ := euOrderForm(t, b, "en")
	if status := postCardOrder(t, b, form); status != http.StatusSeeOther {
		t.Fatalf("the order returned %d", status)
	}
	failed := map[string]any{"id": "cs_test_1", "mode": "payment", "payment_status": "unpaid", "amount_total": 300000, "currency": "dkk"}
	if status := sendEvent(t, b, "evt_eu_failed", "checkout.session.async_payment_failed", failed, webhookSecret); status != http.StatusOK {
		t.Fatalf("the failed payment event returned %d", status)
	}
	return b, stripe
}

// A payment that failed to start leaves its Stripe customer behind. The next attempt uses it.
func TestCardEUCompanyReusesTheCustomerOfAFailedStart(t *testing.T) {
	for name, fail := range map[string]func(*fakeStripe){
		"the checkout failed":           func(f *fakeStripe) { f.loseReply = true },
		"the customer's reply was lost": func(f *fakeStripe) { f.loseSaved = true },
	} {
		t.Run(name, func(t *testing.T) {
			b, stripe, _, _ := euOrderFixture(t)
			mustSaveBilling(t, b, germanCompany)
			form, _ := euOrderForm(t, b, "en")
			fail(stripe)
			_ = postCardOrder(t, b, form)
			if len(stripe.customers) != 1 {
				t.Fatalf("the failed start made %d customers", len(stripe.customers))
			}
			retry := cardCheckoutRetryForm(t, receipt(t, b, "en"))
			if status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/orders", retry, b.site.URL); status != http.StatusSeeOther {
				t.Fatalf("the retry returned %d", status)
			}
			sessions := stripe.sessions()
			if len(stripe.customers) != 1 || len(sessions) == 0 || sessions[len(sessions)-1].Get("customer") != "cus_test_1" {
				t.Fatalf("the retry left %d customers and %d checkouts", len(stripe.customers), len(sessions))
			}
		})
	}
}

// A new payment attempt uses the same Stripe customer with the current address.
func TestCardEUCompanyRestartsAPayment(t *testing.T) {
	b, stripe := euFailedPaymentFixture(t)
	moved := url.Values{}
	for key, value := range germanCompany {
		moved[key] = value
	}
	moved.Set("street", "Beispielweg 2")
	mustSaveBilling(t, b, moved)
	restart := cardCheckoutRetryForm(t, receipt(t, b, "en"))
	if status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/orders", restart, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the restart returned %d", status)
	}
	sessions := stripe.sessions()
	if len(sessions) != 3 || sessions[2].Get("customer") != "cus_test_1" || sessions[2].Get("line_items[0][price_data][unit_amount]") != "300000" || len(stripe.customers) != 1 {
		t.Fatalf("the restart made %d checkouts and %d customers", len(sessions), len(stripe.customers))
	}
	last := stripe.updates[len(stripe.updates)-1]
	if last.Get("customer") != "cus_test_1" || last.Get("address[line1]") != "Beispielweg 2" || last.Has("tax_id_data[0][value]") {
		t.Fatalf("the Stripe customer was updated with %v", last)
	}
	// An open payment is held, not lost, while the number differs from the order's.
	moved.Set("vat_number", "DE987654321")
	mustSaveBilling(t, b, moved)
	if page := receipt(t, b, "en"); strings.Contains(page, "checkout.stripe.invalid") || strings.Contains(page, "requires Denmark") || !strings.Contains(page, "requires your billing details to match the order") {
		t.Error("the order page offers the payment or asks a German company for Denmark")
	}
}

// The page offers card payment exactly when an existing Numina contact allows it.
func TestCardEUOfferFollowsTheNuminaContact(t *testing.T) {
	company := numina.Contact{ID: "own", Name: "Fictional GmbH", Email: "client@example.invalid", CountryCode: "DE"}
	numbered := company
	numbered.VATNumber = "123 456 789"
	danish := numina.Contact{ID: "own", Name: "Fictional Bakery ApS", Email: "client@example.invalid", CountryCode: "DK", CVR: 12345678, VATNumber: "DK12345678"}
	other := numina.Contact{ID: "other", Name: "Other", Email: "other@example.invalid", CountryCode: "DE", VATNumber: "123456789"}
	for name, trial := range map[string]struct {
		billing  url.Values
		linked   bool
		contacts []numina.Contact
		offered  bool
	}{
		"Danish contact with a VAT number":           {offered: true, linked: true, contacts: []numina.Contact{danish}},
		"contact gets the number":                    {billing: germanCompany, linked: true, contacts: []numina.Contact{company}, offered: true},
		"contact has the number in another notation": {billing: germanCompany, linked: true, contacts: []numina.Contact{numbered}, offered: true},
		"number belongs to another contact":          {billing: germanCompany, linked: true, contacts: []numina.Contact{company, other}},
		"number belongs to a stranger's contact":     {billing: germanCompany, contacts: []numina.Contact{other}},
	} {
		t.Run(name, func(t *testing.T) {
			b := euOrderFixtureWithContacts(t, trial.contacts)
			if trial.linked {
				fixtureExec(t, migrationDB(t), `INSERT INTO portal_numina_contacts(client_id,contact_id) VALUES('private-client-key','own')`)
			}
			mustSaveBilling(t, b, trial.billing)
			page := mustPage(t, b, "/portal/requests/"+proposalRequestID+"?lang=en")
			if offered := strings.Contains(page, `name="collection" value="card"`); offered != trial.offered {
				t.Fatalf("card payment offered: %v", offered)
			}
			if !trial.offered {
				return
			}
			form, _ := euOrderForm(t, b, "en")
			if status := postCardOrder(t, b, form); status != http.StatusSeeOther {
				t.Fatalf("the order returned %d", status)
			}
		})
	}
}

// A Danish contact with a VAT number that is not linked yet still gets card payment.
func TestCardDanishContactWithVATNumberIsOffered(t *testing.T) {
	b, _, provider, _ := euOrderFixture(t)
	mustSaveBilling(t, b, nil)
	number := customerNumber("private-client-key")
	provider.contacts["own"] = numina.Contact{ID: "own", Name: "Fictional Bakery ApS", Email: "client@example.invalid", CountryCode: "DK", CVR: 12345678, VATNumber: "DK12345678", CustomerNumber: number}
	form, page := euOrderForm(t, b, "en")
	if !strings.Contains(page, `name="collection" value="card"`) {
		t.Fatal("card payment is not offered")
	}
	if status := postCardOrder(t, b, form); status != http.StatusSeeOther {
		t.Fatalf("the order returned %d", status)
	}
}

// settleMonths records recent payments for every month from first to last, counted back from now.
func settleMonths(t *testing.T, first, last int) {
	t.Helper()
	if _, err := migrationDB(t).Exec(t.Context(), `INSERT INTO portal_order_charges(order_id,period,identity,gross_minor,net_minor,vat_minor,state,provider_ref,settled_at)
 SELECT o.id,to_char(m,'YYYY-MM'),'portal-'||o.id||'-'||to_char(m,'YYYY-MM'),12500,10000,2500,'settled','fixture',now()-interval '1 month'
 FROM portal_orders o, generate_series(date_trunc('month',now()::timestamp)-make_interval(months=>$1),date_trunc('month',now()::timestamp)-make_interval(months=>$2),interval '1 month') m`, first, last); err != nil {
		t.Fatal(err)
	}
}

// A month paid late can put thirteen payments of a running subscription in one year.
func TestCardEUPrivateLimitCountsARunningOrdersLatePayments(t *testing.T) {
	b := placedPrivateOrder(t)
	settleMonths(t, 11, 0)
	assertEURoomLeft(t, b, int64(euPrivateLimitMinor*125/100-375000-12*12500))
	settleMonths(t, 12, 12)
	assertEURoomLeft(t, b, int64(euPrivateLimitMinor*125/100-375000-13*12500))
}

// An ended order counts every month it is billed, also one that is not paid yet.
func TestCardEUPrivateLimitCountsAnEndedOrdersLastMonths(t *testing.T) {
	b := placedPrivateOrder(t)
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_order_ends(order_id,last_month,source,operator_issuer,operator_subject)
 SELECT id,(date_trunc('month',now())+interval '2 months')::date,'operator','https://fixture.invalid','operator' FROM portal_orders`)
	left := int64(euPrivateLimitMinor*125/100 - 375000 - 2*12500)
	assertEURoomLeft(t, b, left)
	fixtureExec(t, migrationDB(t), `ALTER TABLE portal_orders DISABLE TRIGGER USER`)
	defer fixtureExec(t, migrationDB(t), `ALTER TABLE portal_orders ENABLE TRIGGER USER`)
	fixtureExec(t, migrationDB(t), `ALTER TABLE portal_order_ends DISABLE TRIGGER USER`)
	defer fixtureExec(t, migrationDB(t), `ALTER TABLE portal_order_ends ENABLE TRIGGER USER`)
	fixtureExec(t, migrationDB(t), `UPDATE portal_orders SET monthly_from=(date_trunc('month',now())-interval '3 months')::date`)
	fixtureExec(t, migrationDB(t), `UPDATE portal_order_ends SET last_month=(date_trunc('month',now())-interval '1 month')::date`)
	assertEURoomLeft(t, b, left-12500)
	// A year of recent payments does not hide the last month, which is still unpaid.
	fixtureExec(t, migrationDB(t), `UPDATE portal_orders SET monthly_from=(date_trunc('month',now())-interval '13 months')::date`)
	settleMonths(t, 13, 2)
	assertEURoomLeft(t, b, int64(euPrivateLimitMinor*125/100-375000-13*12500))
}

// A withdrawn order keeps its room until Stripe can no longer take a payment for it.
func TestCardEUPrivateLimitKeepsAWithdrawnOrdersRoom(t *testing.T) {
	b := placedPrivateOrder(t)
	owner := migrationDB(t)
	fixtureExec(t, owner, `UPDATE portal_orders SET placed_at=now()-interval '3 years',early_start_at=now()-interval '3 years'`)
	fixtureExec(t, owner, `INSERT INTO portal_order_withdrawals(order_id,client_issuer,client_subject) SELECT id,'https://fixture.invalid','client' FROM portal_orders`)
	free := int64(euPrivateLimitMinor * 125 / 100)
	for _, trial := range []struct {
		name, change string
		left         int64
	}{
		{"the payment page is open", "", free - 375000},
		{"the payment is on its way", `UPDATE portal_card_checkouts SET state='processing' WHERE purpose='one-time'`, free - 375000},
		{"Stripe closed the page", `UPDATE portal_card_checkouts SET state='closed' WHERE purpose='one-time'`, free},
		{"the subscription runs", `UPDATE portal_card_checkouts SET state='paid',subscription_id='sub_late' WHERE purpose='monthly'`, free - 12500},
		{"Stripe just confirmed the end", `INSERT INTO portal_withdrawal_cancellations(subscription_id,order_id,cancel_at) SELECT 'sub_late',id,now() FROM portal_orders`, free - 12500},
		{"no renewal can be on its way", `UPDATE portal_withdrawal_cancellations SET recorded_at=now()-interval '3 days'`, free},
	} {
		if trial.change != "" {
			fixtureExec(t, owner, trial.change)
		}
		t.Log(trial.name)
		assertEURoomLeft(t, b, trial.left)
	}
}

// When Stripe does not confirm the end of monthly billing, it can charge one more month.
func TestCardEUPrivateLimitCountsAnUnconfirmedEnd(t *testing.T) {
	b := placedPrivateOrder(t)
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_order_ends(order_id,last_month,source,operator_issuer,operator_subject)
 SELECT id,(date_trunc('month',now())+interval '2 months')::date,'operator','https://fixture.invalid','operator' FROM portal_orders`)
	fixtureExec(t, owner, `UPDATE portal_card_checkouts SET state='paid',subscription_id='sub_late' WHERE purpose='monthly'`)
	left := int64(euPrivateLimitMinor*125/100 - 375000 - 2*12500)
	assertEURoomLeft(t, b, left-12500)
	fixtureExec(t, owner, `INSERT INTO portal_card_cancellations(subscription_id,order_id,cancel_at) SELECT 'sub_late',id,now()+interval '2 months' FROM portal_orders`)
	assertEURoomLeft(t, b, left)
}

// EU sales can be switched off while Numina or Stripe answers. Nothing more starts then.
func TestCardEUSwitchedOffDuringAnOrder(t *testing.T) {
	t.Run("Numina", func(t *testing.T) {
		b, stripe, provider, _ := euOrderFixture(t)
		mustSaveBilling(t, b, germanCompany)
		form, _ := euOrderForm(t, b, "en")
		provider.onRequest = func() { euFlags(t, b, false) }
		postCardOrder(t, b, form)
		if len(provider.contacts) != 0 || len(stripe.customers) != 0 || len(stripe.sessions()) != 0 {
			t.Fatal("the order went on after EU sales were switched off")
		}
	})
	t.Run("Stripe", func(t *testing.T) {
		b, stripe, _, _ := euOrderFixture(t)
		mustSaveBilling(t, b, germanCompany)
		form, _ := euOrderForm(t, b, "en")
		stripe.onCustomer = func() { euFlags(t, b, false) }
		postCardOrder(t, b, form)
		if len(stripe.customers) != 1 || len(stripe.sessions()) != 0 {
			t.Fatalf("%d customers and %d payments started", len(stripe.customers), len(stripe.sessions()))
		}
	})
}

// Switching EU sales off also stops a new payment for an order already placed.
func TestCardEUSwitchedOffStopsANewPayment(t *testing.T) {
	b, stripe := euFailedPaymentFixture(t)
	restart := cardCheckoutRetryForm(t, receipt(t, b, "en"))
	before, updates := len(stripe.sessions()), len(stripe.updates)
	euFlags(t, b, false)
	if page := receipt(t, b, "en"); strings.Contains(page, "Start card payment") || !strings.Contains(page, "The payment link is not available right now.") {
		t.Error("the receipt offers a payment that cannot start")
	}
	b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/orders", restart, b.site.URL)
	if len(stripe.sessions()) != before || len(stripe.updates) != updates {
		t.Fatal("a new payment reached Stripe while EU sales were off")
	}
	euFlags(t, b, true)
	b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/orders", restart, b.site.URL)
	if len(stripe.sessions()) != before+1 {
		t.Fatal("the payment did not restart when EU sales were on again")
	}
}

// EU customers pay by card only, so a refused invoice order leaves nothing in Numina.
func TestCardEUInvoiceOrderLeavesNuminaAlone(t *testing.T) {
	b, _, provider, _ := euOrderFixture(t)
	mustSaveBilling(t, b, germanCompany)
	form, _ := euOrderForm(t, b, "en")
	form.Set("collection", "invoice")
	b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/orders", form, b.site.URL)
	assertNoOrderIntakeEffects(t, b)
	if len(provider.contacts) != 0 {
		t.Fatal("a refused invoice order created a Numina contact")
	}
}

// savingReader saves other contact details while an order reads its Numina contact.
type savingReader struct {
	billingContactWriter
	t     *testing.T
	b     *browserFixture
	save  func() error
	saved chan error
	once  sync.Once
}

func (r *savingReader) GetContact(ctx context.Context, id string) (numina.Contact, error) {
	// Only the read inside the order's transaction has the details locked.
	if _, err := r.b.pool.Exec(ctx, `SELECT 1 FROM portal_contacts WHERE client_id='private-client-key' FOR NO KEY UPDATE NOWAIT`); err != nil {
		r.once.Do(func() {
			go func() { r.saved <- r.save() }()
			for range 200 {
				var waiting bool
				if err := r.b.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE 'UPDATE portal_contacts%')`).Scan(&waiting); err != nil {
					r.t.Error(err)
					return
				}
				if waiting {
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
			r.t.Error("the other tab's save did not wait for the order")
		})
	}
	return r.billingContactWriter.GetContact(ctx, id)
}

// Another tab that saves a new country waits until the order has committed.
func TestCardEUBillingDetailsAreLockedDuringAnOrder(t *testing.T) {
	b, _, _, _ := euOrderFixture(t)
	mustSaveBilling(t, b, germanCompany)
	form, _ := euOrderForm(t, b, "en")
	client := authenticateExistingMember(t, b, "card-client")
	var revision int64
	if err := b.pool.QueryRow(t.Context(), `SELECT revision FROM portal_contacts WHERE client_id='private-client-key'`).Scan(&revision); err != nil {
		t.Fatal(err)
	}
	api, ok := b.svc.billingContactReader().(billingContactWriter)
	if !ok {
		t.Fatal("the fixture cannot prepare Numina contacts")
	}
	reader := &savingReader{billingContactWriter: api, t: t, b: b, saved: make(chan error, 1), save: func() error {
		return b.svc.saveContact(t.Context(), client, contactData{Name: "Fictional Client", Email: "client@example.invalid", Revision: revision, BillingGiven: true,
			Billing: billingDetails{Country: "DK", Street: "Example Street 1", Zip: "1234", City: "Berlin"}})
	}}
	b.svc.LinkBillingContactReader(reader)
	postCardOrder(t, b, form)
	select {
	case err := <-reader.saved:
		if err != nil {
			t.Fatalf("the other tab could not save after the order: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the other tab never saved")
	}
	var treatment, number, country string
	if err := b.pool.QueryRow(t.Context(), `SELECT o.vat_treatment,o.vat_number,c.billing_country FROM portal_orders o JOIN portal_contacts c ON c.client_id=o.client_id`).Scan(&treatment, &number, &country); err != nil {
		t.Fatal(err)
	}
	if treatment != vatEUReverse || number != "DE123456789" || country != "DK" {
		t.Fatalf("the order is %s for %q and the saved country is %s", treatment, number, country)
	}
}

func TestCardTermsThatMentionVAT(t *testing.T) {
	for terms, claims := range map[string]bool{
		"Price includes VAT.":                      true,
		"DKK 500, of which 25% VAT":                true,
		"Prisen er inkl. moms.":                    true,
		"Prisen er med moms.":                      true,
		"Momsen er inkluderet i prisen":            true,
		"Excluding VAT. Hosting with VAT":          true,
		"One iteration":                            false,
		"Prices do not include VAT":                false,
		"Hosting is included, excl. VAT":           false,
		"Prisen er ekskl. moms":                    false,
		"Hosting er inkluderet, uden dansk moms":   false,
		"Prisen er ikke inkl. moms":                false,
		"Prices are not excluding VAT.":            true,
		"The price is not actually excluding VAT.": true,
		"Prisen er ikke ekskl. moms":               true,
		"VAT is not included.":                     false,
		"Moms er ikke inkluderet":                  false,
	} {
		if claimsVAT(terms) != claims {
			t.Errorf("%q claims VAT: %v", terms, !claims)
		}
		for name, quote := range map[string]projectProposal{"one-time": {OneTimeMinor: 500, OneTimeTerms: terms}, "monthly": {MonthlyMinor: 500, MonthlyTerms: terms}} {
			if _, ok := quote.withoutVAT(); ok == claims {
				t.Errorf("a quote with the %s terms %q was accepted without VAT: %v", name, terms, ok)
			}
		}
	}
}

// A quote that says VAT is included is neither offered nor ordered without VAT.
func TestCardEUCompanyNeedsTermsWithoutVAT(t *testing.T) {
	b, stripe, provider, _ := euOrderFixture(t)
	mustSaveBilling(t, b, germanCompany)
	form, _ := euOrderForm(t, b, "da")
	fixtureExec(t, migrationDB(t), `ALTER TABLE portal_proposals DISABLE TRIGGER USER`)
	defer fixtureExec(t, migrationDB(t), `ALTER TABLE portal_proposals ENABLE TRIGGER USER`)
	fixtureExec(t, migrationDB(t), `UPDATE portal_proposals SET monthly_terms='Prisen er med moms.'`)
	page := mustPage(t, b, "/portal/requests/"+proposalRequestID+"?lang=da")
	if strings.Contains(page, `name="collection" value="card"`) || !strings.Contains(page, "ned@devantler.tech, så finder vi") {
		t.Error("the page offers the order or does not say what to do")
	}
	postCardOrder(t, b, form)
	assertNoOrderIntakeEffects(t, b)
	if len(stripe.sessions()) != 0 || len(provider.contacts) > 1 {
		t.Fatal("a refused order reached Stripe")
	}
}

// shareNewOffer replaces the fixture's accepted offer with one the customer has yet to accept.
func shareNewOffer(t *testing.T, b *browserFixture) {
	t.Helper()
	operator := enroll(t, b.svc, b.f, "eu-offer-operator", "operator-workspace", "operator")
	offer := projectProposal{Key: secret(), Expected: 1, Scope: "Fictional new scope", Deliverables: "Fictional deliverables", Currency: "DKK", OneTimeMinor: 375000, OneTimeTerms: "One iteration"}
	if err := b.svc.persistProposal(t.Context(), operator, proposalRequestID, offer); err != nil {
		t.Fatal(err)
	}
	if err := b.svc.persistVisibilityChecked(t.Context(), operator, proposalRequestID, visibilityDecision{Key: secret(), ExpectedEvent: 1, ExpectedProposal: 2, Proposal: 2, Action: "share"}, nil); err != nil {
		t.Fatal(err)
	}
}

// offerPages are the pages of a shared offer that the customer reads before accepting it.
func offerPages(t *testing.T, b *browserFixture, lang string) map[string]string {
	t.Helper()
	path := "/portal/requests/" + proposalRequestID
	page := mustPage(t, b, path+"?lang="+lang)
	status, review, _ := b.request(http.MethodPost, path+"/proposal-review", workNativeForm(t, page, "proposal-review"), b.site.URL)
	if status != http.StatusOK {
		t.Fatalf("the review returned %d", status)
	}
	return map[string]string{"offer": page, "accept page": review}
}

// The offer names the payment methods that apply. While the customer's country is not
// known, it names all of them and says who can use an invoice.
func TestCardOfferNamesThePaymentMethodsThatApply(t *testing.T) {
	b, _, _, _ := euOrderFixture(t)
	shareNewOffer(t, b)
	invoice := map[string]string{"en": "Invoice (bank transfer)", "da": "Faktura (bankoverførsel)"}
	card := map[string]string{"en": "Card or MobilePay through Stripe", "da": "Kort eller MobilePay via Stripe"}
	label := map[string]string{"en": "Accepted payment methods: ", "da": "Betalingsmåder: "}
	danishOnly := map[string]string{"en": ". Customers in Denmark can also pay by invoice (bank transfer).", "da": ". Kunder i Danmark kan også betale med faktura (bankoverførsel)."}
	for _, customer := range []struct {
		name    string
		country func()
		want    func(lang string) string
	}{
		{"no country yet", func() {
			fixtureExec(t, b.pool, `UPDATE portal_contacts SET billing_country='',street='',zip='',city=''`)
		}, func(lang string) string { return card[lang] + danishOnly[lang] }},
		{"Denmark", func() { mustSaveBilling(t, b, nil) }, func(lang string) string { return invoice[lang] + "; " + card[lang] + "." }},
		{"another EU country", func() { mustSaveBilling(t, b, germanPrivate) }, func(lang string) string { return card[lang] + "." }},
	} {
		customer.country()
		for lang := range label {
			for step, body := range offerPages(t, b, lang) {
				_, methods, _ := strings.Cut(body, `<p id="accepted-payment-methods">`)
				if methods, _, _ = strings.Cut(methods, "</p>"); methods != label[lang]+customer.want(lang) {
					t.Errorf("%s, %s: the %s says %q", customer.name, lang, step, methods)
				}
			}
		}
	}
}

// A company reads on the offer that it orders without VAT, unless something still
// keeps it from ordering: then the order page shows the prices with VAT.
func TestCardEUOfferAnnouncesPricesWithoutVAT(t *testing.T) {
	stranger := numina.Contact{ID: "other", Name: "Other", Email: "other@example.invalid", CountryCode: "DE", VATNumber: "123456789"}
	for name, trial := range map[string]struct {
		contacts []numina.Contact
		want     string
	}{
		"can order":    {want: "Your company has a valid VAT number in another EU country, so the prices on the order page are without VAT."},
		"cannot order": {contacts: []numina.Contact{stranger}, want: "All prices in this proposal include VAT."},
	} {
		t.Run(name, func(t *testing.T) {
			b := euOrderFixtureWithContacts(t, trial.contacts)
			mustSaveBilling(t, b, germanCompany)
			shareNewOffer(t, b)
			for step, body := range offerPages(t, b, "en") {
				if _, note, _ := strings.Cut(body, `<p id="offer-vat-note">`); !strings.Contains(strings.Split(note, "</p>")[0], trial.want) {
					t.Errorf("the %s does not say %q", step, trial.want)
				}
			}
		})
	}
}

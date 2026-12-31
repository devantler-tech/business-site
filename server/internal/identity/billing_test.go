package identity

import (
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/numina"
)

// fakeNumina is an in-memory Numina company with the API's retry semantics:
// creating contacts and invoices and sending honour Idempotency-Key.
type fakeNumina struct {
	mu               sync.Mutex
	contacts         map[string]numina.Contact
	invoices         map[string]*fakeInvoice
	keys             map[string]string
	sends            int
	contactCreates   int
	contactWrites    int
	failContactReply bool // store the contact, then answer 500 as if the reply was lost
	failCreateReply  bool // store the invoice, then answer 500 as if the reply was lost
	failBookReply    bool // book the invoice, then answer 500 as if the reply was lost
	forbidBook       bool
	failGetInvoice   bool  // answer one invoice read with 500
	forbidSend       bool  // a sandbox company cannot send email
	totalOffset      int64 // added to a created invoice's total, as a wrong VAT code would
	onCreate         func()
	onBook           func()
	onRequest        func()
	next             int
}

type fakeInvoice struct {
	numina.Invoice
	Booked bool
	Items  []numina.Line
	VAT    string
	Due    string
}

func newFakeNumina(t *testing.T) (*fakeNumina, InvoiceBilling) {
	t.Helper()
	f := &fakeNumina{contacts: map[string]numina.Contact{}, invoices: map[string]*fakeInvoice{}, keys: map[string]string{}}
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	client, err := numina.New(server.URL, "fixture-token", server.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	return f, InvoiceBilling{Numina: client, SalesAccount: 1000, VATCode: "U25", Now: time.Now}
}

func (f *fakeNumina) id(prefix string) string {
	f.next++
	return prefix + "-" + string(rune('a'+f.next))
}

func (f *fakeNumina) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer fixture-token" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if f.onRequest != nil {
		f.onRequest()
	}
	reply := func(status int, v any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case r.Method == "POST" && r.URL.Path == "/v1/contacts":
		f.contactWrites++
		key := r.Header.Get("Idempotency-Key")
		if id, ok := f.keys[key]; ok {
			reply(201, f.contacts[id])
			return
		}
		var c numina.Contact
		_ = json.NewDecoder(r.Body).Decode(&c)
		for _, other := range f.contacts {
			if (c.CVR != 0 && other.CVR == c.CVR) || (c.VATNumber != "" && other.VATNumber == c.VATNumber) {
				reply(409, map[string]string{"error": "conflict"})
				return
			}
		}
		c.ID = f.id("contact")
		f.contacts[c.ID] = c
		f.contactCreates++
		f.keys[key] = c.ID
		if f.failContactReply {
			f.failContactReply = false
			reply(500, map[string]string{"error": "internal"})
			return
		}
		reply(201, c)
	case r.Method == "GET" && r.URL.Path == "/v1/contacts":
		var found []numina.Contact
		for _, c := range f.contacts {
			if strings.Contains(c.Name, r.URL.Query().Get("search")) {
				found = append(found, c)
			}
		}
		reply(200, map[string]any{"contacts": found, "has_more": false, "next_offset": 0})
	case len(parts) == 3 && parts[1] == "contacts":
		c, ok := f.contacts[parts[2]]
		if !ok {
			reply(404, map[string]string{"error": "not_found"})
			return
		}
		if r.Method == "PUT" {
			f.contactWrites++
			// Numina keeps every field the request leaves out.
			_ = json.NewDecoder(r.Body).Decode(&c)
			c.ID = parts[2]
			f.contacts[c.ID] = c
		}
		reply(200, c)
	case r.Method == "POST" && r.URL.Path == "/v1/invoices":
		key := r.Header.Get("Idempotency-Key")
		if id, ok := f.keys[key]; ok {
			reply(201, f.invoices[id].Invoice)
			return
		}
		var in numina.NewInvoice
		_ = json.NewDecoder(r.Body).Decode(&in)
		var total int64
		for _, line := range in.Items {
			net, _ := numina.Minor(line.UnitPrice)
			total += int64(line.Quantity) * net * 125 / 100
		}
		inv := &fakeInvoice{Invoice: numina.Invoice{ID: f.id("invoice"), Type: "invoice", Status: "draft", ContactID: in.ContactID, IssueDate: in.IssueDate, Memo: in.Memo, Currency: in.Currency, Total: numina.Amount(total + f.totalOffset)}, Items: in.Items, VAT: in.VATCode, Due: in.DueDate}
		if f.onCreate != nil {
			f.onCreate()
		}
		f.invoices[inv.ID] = inv
		if f.failCreateReply {
			// The invoice exists, but the caller never learns its ID, and
			// a failed request frees its key, exactly as Numina documents.
			f.failCreateReply = false
			reply(500, map[string]string{"error": "server_error"})
			return
		}
		f.keys[key] = inv.ID
		reply(201, inv.Invoice)
	case r.Method == "GET" && r.URL.Path == "/v1/invoices":
		var list []numina.Invoice
		for _, inv := range f.invoices {
			if inv.ContactID == r.URL.Query().Get("contact_id") {
				list = append(list, inv.Invoice)
			}
		}
		reply(200, map[string]any{"invoices": list, "has_more": false, "next_offset": 0})
	case len(parts) >= 3 && parts[1] == "invoices":
		inv, ok := f.invoices[parts[2]]
		if !ok {
			reply(404, map[string]string{"error": "not_found"})
			return
		}
		switch {
		case r.Method == "POST" && len(parts) == 4 && parts[3] == "book":
			if f.forbidBook {
				reply(403, map[string]string{"error": "forbidden"})
				return
			}
			if f.onBook != nil {
				f.onBook()
			}
			if !inv.Booked {
				inv.Booked, inv.Status = true, "sent"
				number := len(f.invoices)
				inv.InvoiceNumber = &number
				open := "open"
				inv.PaymentState = &open
				owed := numina.Amount(0)
				inv.OutstandingBalance = &owed
			}
			if f.failBookReply {
				f.failBookReply = false
				reply(500, map[string]string{"error": "server_error"})
				return
			}
			reply(200, inv.Invoice)
		case r.Method == "POST" && len(parts) == 4 && parts[3] == "send":
			if f.forbidSend {
				reply(403, map[string]string{"error": "forbidden"})
				return
			}
			if key := r.Header.Get("Idempotency-Key"); f.keys[key] != inv.ID {
				f.keys[key] = inv.ID
				f.sends++
			}
			reply(200, inv.Invoice)
		case r.Method == "GET" && len(parts) == 3:
			if f.failGetInvoice {
				f.failGetInvoice = false
				reply(500, map[string]string{"error": "server_error"})
				return
			}
			reply(200, inv.Invoice)
		default:
			reply(404, map[string]string{"error": "not_found"})
		}
	default:
		reply(404, map[string]string{"error": "not_found"})
	}
}

// confirmDenmark sets every contact's country to DK, as the operator does in Numina.
func (f *fakeNumina) confirmDenmark() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, c := range f.contacts {
		c.CountryCode = "DK"
		f.contacts[id] = c
	}
}

// cancel closes every invoice the way a credit note, a write-off or a
// reversal does: `paid` with nothing outstanding, but none of it paid.
func (f *fakeNumina) cancel() {
	f.pay("paid", "0")
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, inv := range f.invoices {
		inv.Settlement = &numina.Settlement{Paid: "0", Credited: inv.Total, WrittenOff: "0"}
	}
}

// pay sets the invoice's Numina payment state and outstanding balance. A paid
// invoice with nothing outstanding was paid in full.
func (f *fakeNumina) pay(state, outstanding string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, inv := range f.invoices {
		s, o := state, json.Number(outstanding)
		inv.PaymentState, inv.OutstandingBalance = &s, &o
		inv.Settlement = &numina.Settlement{Paid: "0", Credited: "0", WrittenOff: "0"}
		if state == "paid" && outstanding == "0" {
			inv.Settlement.Paid = inv.Total
		}
	}
}

func (f *fakeNumina) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.invoices)
}

func billingFlags(t *testing.T, b *browserFixture, billing any) {
	t.Helper()
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing"), []any{true, true, true, true, true, true, billing})
}

// billingFixture accepts the shared fictional proposal (2995 DKK + 99 DKK/month)
// as the signed-in client, with invoice billing switched on.
func billingFixture(t *testing.T) *browserFixture {
	t.Helper()
	return acceptFixtureForBilling(t, acceptanceFixture(t))
}

func acceptFixtureForBilling(t *testing.T, b *browserFixture) *browserFixture {
	t.Helper()
	if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/proposal-acceptance", acceptanceForm(t, b), b.site.URL); status != 303 {
		t.Fatalf("acceptance=%d", status)
	}
	billingFlags(t, b, true)
	confirmationFixture(t, b)
	if _, err := b.pool.Exec(b.f.ctx, `INSERT INTO portal_contacts(client_id,name,email,company,revision,email_verified,email_verified_at,billing_country,street,zip,city)
 VALUES('private-client-key','Fictional Client','client@example.invalid','Fictional Bakery ApS',1,true,now(),'DK','Testvej 1','1000','Testby')`); err != nil {
		t.Fatal(err)
	}
	return b
}

// orderFormFields reads the receipt and its order form's acceptance and CSRF token.
func orderFormFields(t *testing.T, b *browserFixture, lang string) (url.Values, string) {
	t.Helper()
	status, body, _ := b.request("GET", "/portal/requests/"+proposalRequestID+"?lang="+lang, nil, "")
	return checkoutFormFields(t, status, body, lang), body
}

func checkoutFormFields(t *testing.T, status int, body, lang string) url.Values {
	t.Helper()
	acceptance := regexp.MustCompile(`name="acceptance" value="([A-Z2-7]{26})"`).FindStringSubmatch(body)
	csrf := csrfInput.FindStringSubmatch(body)
	if status != 200 || len(acceptance) != 2 || len(csrf) != 2 {
		t.Fatalf("receipt has no order form: %d", status)
	}
	terms := regexp.MustCompile(`name="terms_hash" value="([a-f0-9]{64})"`).FindStringSubmatch(body)
	if len(terms) != 2 {
		t.Fatal("order form has no agreement revision")
	}
	fields := url.Values{"csrf_token": {html.UnescapeString(csrf[1])}, "lang": {lang}, "acceptance": {acceptance[1]}, "terms_hash": {terms[1]}}
	if strings.Contains(body, `name="early_start" value="yes" required`) {
		fields.Set("early_start", "yes")
	}
	if strings.Contains(body, `name="pace_early_start" value="yes" required`) {
		fields.Set("pace_early_start", "yes")
	}
	if strings.Contains(body, `name="terms_accepted" value="yes" required`) {
		fields.Set("terms_accepted", "yes")
	}
	return fields
}

// orderForm reads the receipt's own order form.
func orderForm(t *testing.T, b *browserFixture, lang string) url.Values {
	t.Helper()
	f, body := orderFormFields(t, b, lang)
	if !strings.Contains(body, `name="collection" value="invoice"`) {
		t.Fatal("receipt has no invoice path")
	}
	// The Consumer Contracts Act, section 12: the price comes just before a
	// button that says the order obliges the client to pay.
	button := map[string]string{"da": "Bestil med betalingspligt", "en": "Order with obligation to pay"}[lang]
	_, form, found := strings.Cut(body, `id="order-boundary"`)
	if summary, label := strings.Index(form, dkk(lang, 2995)), strings.Index(form, ">"+button+"</button>"); !found || summary < 0 || label < summary || !strings.Contains(form[summary:label], "99 DKK") {
		t.Fatalf("%s order form lacks its price summary before the %q button", lang, button)
	}
	f.Set("collection", "invoice")
	return f
}

// placeInvoiceOrder submits the receipt's own order form for the invoice path.
func placeInvoiceOrder(t *testing.T, b *browserFixture) {
	t.Helper()
	if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/orders", orderForm(t, b, "en"), b.site.URL); status != 303 {
		t.Fatal("order refused")
	}
}

func TestOrderRetainsExplicitlyAcceptedVersionWithAPrivateReplacement(t *testing.T) {
	b := billingFixture(t)
	customer := b.client
	first := orderForm(t, b, "en")
	triageSignIn(t, b, "replacement-draft-operator", "operator-workspace", "operator")
	draft := proposalForm(t, b)
	draft.Set("one_time_dkk", "4200")
	saveFixtureProposal(t, b, draft)
	b.client = customer

	reopened := orderForm(t, b, "en")
	if reopened.Get("acceptance") != first.Get("acceptance") {
		t.Fatal("the private draft changed the accepted agreement on the order form")
	}
	path := "/portal/requests/" + proposalRequestID + "/orders"
	for range 2 {
		if status, _, _ := b.request(http.MethodPost, path, first, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("the accepted order or its retry returned %d", status)
		}
	}
	var count int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_orders o
 JOIN portal_proposal_acceptances a ON (a.id,a.request_id,a.client_id)=(o.acceptance_id,o.request_id,o.client_id)
 WHERE o.request_id=$1 AND o.acceptance_id=$2 AND a.proposal_version=1 AND o.one_time_minor=299500`, proposalRequestID, first.Get("acceptance")).Scan(&count); err != nil || count != 1 {
		t.Fatalf("the order did not retain the accepted version and price: count=%d, %v", count, err)
	}
}

func chargeStates(t *testing.T, b *browserFixture) map[string]string {
	t.Helper()
	rows, err := b.pool.Query(b.f.ctx, `SELECT period,state FROM portal_order_charges`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	states := map[string]string{}
	for rows.Next() {
		var period, state string
		if err := rows.Scan(&period, &state); err != nil {
			t.Fatal(err)
		}
		states[period] = state
	}
	return states
}

// TestInvoiceBillingOrderToSettlement follows one order from the client's
// choice to a settled Numina invoice, including the next month's invoice.
func TestInvoiceBillingOrderToSettlement(t *testing.T) {
	b := billingFixture(t)
	fake, cfg := newFakeNumina(t)
	f := orderForm(t, b, "da")
	path := "/portal/requests/" + proposalRequestID + "/orders"
	for range 2 {
		if status, _, h := b.request("POST", path, f, b.site.URL); status != 303 || h.Get("Location") != "/portal/requests/"+proposalRequestID+"?lang=da" {
			t.Fatalf("order/retry=%d", status)
		}
	}
	card := url.Values{}
	for k, v := range f {
		card[k] = v
	}
	card.Set("collection", "card")
	if status, _, _ := b.request("POST", path, card, b.site.URL); status != 403 {
		t.Fatalf("second collection path admitted: %d", status)
	}
	var orders int
	if err := b.pool.QueryRow(b.f.ctx, `SELECT count(*) FROM portal_orders WHERE collection='invoice' AND one_time_minor=299500 AND monthly_minor=9900`).Scan(&orders); err != nil || orders != 1 {
		t.Fatal("order not recorded exactly once with the accepted amounts", err)
	}
	var oneTimestamp bool
	if err := b.pool.QueryRow(b.f.ctx, `SELECT monthly_from=(date_trunc('month',placed_at AT TIME ZONE 'Europe/Copenhagen')+interval '1 month')::date FROM portal_orders`).Scan(&oneTimestamp); err != nil || !oneTimestamp {
		t.Fatal("the first billed month does not follow the order's own timestamp", err)
	}
	fixtureExec(t, b.pool, `UPDATE portal_contacts SET billing_country='',cvr='',street='',zip='',city=''`)
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil || fake.count() != 0 || chargeStates(t, b)["acceptance"] != "held" {
		t.Fatal("an invoice was made before the contact's country was confirmed", err)
	}
	fake.confirmDenmark()
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	if fake.count() != 1 || fake.sends != 1 || fake.contactCreates != 1 || chargeStates(t, b)["acceptance"] != "booked" {
		t.Fatalf("acceptance invoice not created, booked and sent once: %d %d %v", fake.count(), fake.sends, chargeStates(t, b))
	}
	for _, inv := range fake.invoices {
		if !inv.Booked || inv.VAT != "U25" || len(inv.Items) != 1 || inv.Items[0].UnitPrice != "2396.00" || inv.Items[0].VATCode != "U25" || !strings.Contains(inv.Memo, "portal-") || !strings.HasSuffix(inv.Memo, "-acceptance") {
			t.Fatalf("invoice content differs: %+v", inv)
		}
	}
	for _, c := range fake.contacts {
		if c.Name != "Fictional Bakery ApS" || c.Email != "client@example.invalid" || c.AttnPerson != "Fictional Client" {
			t.Fatalf("contact differs: %+v", c)
		}
	}
	// Repeating the run changes nothing at Numina.
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil || fake.count() != 1 || fake.sends != 1 || fake.contactCreates != 1 {
		t.Fatal("repeated sync duplicated work", err)
	}
	// An unmatched payment is not settlement; a matched one is.
	fake.pay("covered_by_unmatched_payments", "2995.00")
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil || chargeStates(t, b)["acceptance"] != "booked" {
		t.Fatal("unmatched payment settled the order", err)
	}
	fake.pay("paid", "0")
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil || chargeStates(t, b)["acceptance"] != "settled" {
		t.Fatal("paid invoice not settled", err)
	}
	// Next month, the monthly invoice is created in advance.
	month := syncNextMonth(t, b, cfg)
	if states := chargeStates(t, b); len(states) != 2 || states[month] != "booked" || fake.count() != 2 {
		t.Fatalf("monthly invoice not created for %s: %v", month, states)
	}
	status, body, _ := b.request("GET", "/portal/requests/"+proposalRequestID+"?lang=da", nil, "")
	if status != 200 || !strings.Contains(body, "Accepteret tilbud: 2.995 DKK — betalt") || !strings.Contains(body, month+": 99 DKK — faktureret, afventer betaling") || strings.Contains(body, `name="collection"`) {
		t.Fatal("client receipt does not show the order's invoices")
	}
	triageSignIn(t, b, "billing-operator", "operator-workspace", "operator")
	status, body, _ = b.request("GET", "/portal/operator/requests/"+proposalRequestID, nil, "")
	if status != 200 || !strings.Contains(body, `data-charge-state="settled"`) || !strings.Contains(body, "Order and billing") ||
		!strings.Contains(body, "Accepted proposal: 2,995 DKK — paid") || !strings.Contains(body, month+": 99 DKK — invoiced") {
		t.Fatal("operator detail does not show the order")
	}
}

// TestInvoiceBillingRecoversALostCreateReply proves that an invoice created
// at Numina whose reply was lost is found by its memo, not created twice.
func TestInvoiceBillingRecoversALostCreateReply(t *testing.T) {
	b, fake, cfg := danishOrderFixture(t)
	fake.failCreateReply = true
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err == nil || chargeStates(t, b)["acceptance"] != "pending" {
		t.Fatal("lost reply was not reported as a failed charge")
	}
	fake.failBookReply = true
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err == nil || chargeStates(t, b)["acceptance"] != "created" {
		t.Fatal("lost booking reply was not reported as a failed charge")
	}
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	if fake.count() != 1 || chargeStates(t, b)["acceptance"] != "booked" || fake.sends != 1 {
		t.Fatalf("retries duplicated the invoice or never sent it: %d invoices, %d sends", fake.count(), fake.sends)
	}
}

func TestInvoiceBillingWithdrawalDuringSync(t *testing.T) {
	for _, step := range []string{"create", "book"} {
		t.Run(step, func(t *testing.T) {
			b, fake, cfg := danishOrderFixture(t)
			form := withdrawalForm(t, b, "en")
			done := make(chan int, 1)
			during := func() {
				status, _, _ := b.request("POST", withdrawalPath, form, b.site.URL)
				done <- status
			}
			if step == "create" {
				fake.onCreate = during
			} else {
				fake.onBook = during
			}
			for range 2 {
				if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case status := <-done:
				if status != 303 {
					t.Fatal("withdrawal refused", status)
				}
			default:
				t.Fatal("the provider call did not run")
			}
			for _, inv := range fake.invoices {
				if inv.Booked != (step == "book") || fake.sends != 0 {
					t.Fatalf("after withdrawal during %s: booked=%t sends=%d", step, inv.Booked, fake.sends)
				}
			}
			if step == "book" && chargeStates(t, b)["acceptance"] != "booked" {
				t.Fatal("the booked invoice is missing for the credit note")
			}
			// An unsent draft doesn't keep the project open. A sent invoice does until it is credited.
			if step == "create" {
				assertCloseReason(t, b, "")
				for _, inv := range fake.invoices {
					inv.Status, inv.Booked, inv.InvoiceNumber = "sent", true, new(9)
				}
				if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil {
					t.Fatal(err)
				}
			}
			assertCloseReason(t, b, "payment")
			fake.cancel()
			if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil {
				t.Fatal(err)
			}
			assertCloseReason(t, b, "")
		})
	}
}

func TestInvoiceBillingSendsAfterLostBookingOfCorrectedDraft(t *testing.T) {
	b, fake, cfg := danishOrderFixture(t)
	heldForAWrongTotal(t, b, fake, cfg)
	for _, inv := range fake.invoices {
		inv.Total = numina.Amount(299500)
	}
	fake.failBookReply = true
	if b.svc.SyncInvoiceBilling(t.Context(), cfg) == nil {
		t.Fatal("expected a lost booking reply")
	}
	for range 2 {
		if _, sent := bookedAfterSync(t, b, cfg); !sent || fake.sends != 1 {
			t.Fatalf("sent=%t, sends=%d", sent, fake.sends)
		}
	}
}

func TestInvoiceBillingLeavesManualBookingAfterRefusalToOwner(t *testing.T) {
	b, fake, cfg := danishOrderFixture(t)
	fake.forbidBook = true
	if b.svc.SyncInvoiceBilling(t.Context(), cfg) == nil {
		t.Fatal("expected a booking refusal")
	}
	for _, inv := range fake.invoices {
		inv.Status, inv.Booked, inv.InvoiceNumber = "sent", true, new(9)
	}
	if _, sent := bookedAfterSync(t, b, cfg); !sent || fake.sends != 0 {
		t.Fatal("the portal sent a manually booked invoice")
	}
}

func TestInvoiceBillingHoldsDifferentBookedAmounts(t *testing.T) {
	for _, test := range []struct {
		currency, amount, want string
	}{
		{"DKK", "299.00", "299 DKK"},
		{"EUR", "2995.00", "2995 EUR"},
	} {
		t.Run(test.currency, func(t *testing.T) {
			b, fake, cfg := danishOrderFixture(t)
			heldForAWrongTotal(t, b, fake, cfg)
			for _, inv := range fake.invoices {
				inv.Total, inv.Currency = json.Number(test.amount), test.currency
				inv.Status, inv.Booked, inv.InvoiceNumber = "sent", true, new(9)
			}
			fake.pay("paid", "0")
			for range 2 {
				if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil {
					t.Fatal(err)
				}
			}
			if fake.sends != 0 || chargeStates(t, b)["acceptance"] != "held" {
				t.Error("the operator's invoice was sent or funded the charge")
			}
			withdraw(t, b)
			b.svc.LinkBillingContactReader(cfg.Numina)
			_, body, form := operatorOrderForm(t, b, "owner")
			if !strings.Contains(body, "2,995 DKK") || !strings.Contains(body, test.want) {
				t.Error("missing invoice and charge amounts")
			}
			da := mustPage(t, b, "/portal/operator/requests/"+proposalRequestID+"?lang=da")
			if !strings.Contains(da, "2.995 DKK") || !strings.Contains(da, "Beløbet på fakturaen er "+test.want) {
				t.Error("missing Danish invoice and charge amounts")
			}
			form.Set("owed_dkk", "0")
			if status, _, _ := b.request("POST", settlementPath, form, b.site.URL); status != 303 {
				t.Fatal(status)
			}
			if strings.Contains(operatorInbox(t, b, "en"), "Refund 2,995 DKK by bank transfer") {
				t.Error("refund assumes full payment in DKK")
			}
		})
	}
}

// TestInvoiceBillingHoldsAnInvoiceClosedWithoutPayment covers an invoice the
// operator credited, wrote off or reversed in Numina. Numina then reports it
// `paid` with nothing outstanding, but no money arrived (#1514).
func TestInvoiceBillingHoldsAnInvoiceClosedWithoutPayment(t *testing.T) {
	b := billingFixture(t)
	fake, cfg := newFakeNumina(t)
	placeInvoiceOrder(t, b)
	fake.contacts["contact-x"] = numina.Contact{ID: "contact-x", Name: "Fictional Bakery ApS", Email: "client@example.invalid", CountryCode: "DK"}
	// Booked, but the send failed, so the charge is still unsent.
	fake.forbidSend = true
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil || fake.count() != 1 || fake.sends != 0 || chargeStates(t, b)["acceptance"] != "booked" {
		t.Fatalf("order was not booked: %v", err)
	}
	fake.cancel()
	fake.forbidSend = false
	// Held on every pass, and the cancelled invoice is never sent or replaced.
	for range 3 {
		if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil || chargeStates(t, b)["acceptance"] != "held" || fake.sends != 0 || fake.count() != 1 {
			t.Fatalf("an invoice closed without payment was not held: %v %v sends=%d invoices=%d", err, chargeStates(t, b), fake.sends, fake.count())
		}
	}
	assertCloseReason(t, b, "hosting")
	// The operator books a replacement with the reference: the charge follows
	// that invoice, and its payment settles the order.
	var total json.Number
	for _, inv := range fake.invoices {
		total = inv.Total
	}
	number, open := 77, "open"
	fake.invoices["replacement"] = &fakeInvoice{Booked: true, Invoice: numina.Invoice{ID: "replacement", Type: "invoice", Status: "sent", ContactID: "contact-x", Currency: "DKK", InvoiceNumber: &number, PaymentState: &open, OutstandingBalance: &total, Total: total, Memo: "Portal reference: " + identityOf(t, b, "acceptance")}}
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil || chargeStates(t, b)["acceptance"] != "booked" || fake.sends != 0 {
		t.Fatalf("the replacement invoice was not adopted: %v %v", err, chargeStates(t, b))
	}
	assertCloseReason(t, b, "payment")
	paid, zero := "paid", json.Number("0")
	fake.invoices["replacement"].PaymentState, fake.invoices["replacement"].OutstandingBalance = &paid, &zero
	fake.invoices["replacement"].Settlement = &numina.Settlement{Paid: total, Credited: "0", WrittenOff: "0"}
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil || chargeStates(t, b)["acceptance"] != "settled" {
		t.Fatalf("the paid replacement did not settle the order: %v %v", err, chargeStates(t, b))
	}
}

// TestInvoiceBillingHoldsWhatItMustNotDecide covers a customer outside
// Denmark, a sandbox company that cannot email, and a missing contact.
func TestInvoiceBillingHoldsWhatItMustNotDecide(t *testing.T) {
	b := billingFixture(t)
	fake, cfg := newFakeNumina(t)
	placeInvoiceOrder(t, b)
	fake.contacts["contact-x"] = numina.Contact{ID: "contact-x", Name: "Fictional Bakery ApS", Email: "client@example.invalid", CountryCode: "SE"}
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil || fake.count() != 0 || chargeStates(t, b)["acceptance"] != "held" {
		t.Fatalf("foreign customer was invoiced with Danish VAT: %v", err)
	}
	if fake.contactCreates != 0 {
		t.Fatal("existing Numina contact with the same email was duplicated")
	}
	fake.contacts["contact-x"] = numina.Contact{ID: "contact-x", Name: "Fictional Bakery ApS", Email: "client@example.invalid", CountryCode: "DK"}
	fake.forbidSend = true
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil || fake.count() != 1 || fake.sends != 0 || chargeStates(t, b)["acceptance"] != "booked" {
		t.Fatalf("held charge was not resumed, or a sandbox send failure blocked booking: %v", err)
	}
	if _, err := b.pool.Exec(b.f.ctx, `DELETE FROM portal_numina_contacts`); err == nil {
		t.Fatal("runtime can delete the contact mapping")
	}
}

// TestInvoiceBillingStaysClosedWhenTheGateIsOff covers the default state.
func TestInvoiceBillingStaysClosedWhenTheGateIsOff(t *testing.T) {
	b := billingFixture(t)
	f := orderForm(t, b, "en")
	for _, off := range []any{false, "true", nil} {
		billingFlags(t, b, off)
		status, body, _ := b.request("GET", "/portal/requests/"+proposalRequestID, nil, "")
		if status != 200 || strings.Contains(body, "portal-order") {
			t.Fatalf("gate %v showed the order form", off)
		}
		if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/orders", f, b.site.URL); status != 404 {
			t.Fatalf("gate %v admitted an order: %d", off, status)
		}
	}
	billingFlags(t, b, true)
	if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/orders", f, b.site.URL); status != 303 {
		t.Fatal("order refused with the gate on")
	}
	billingFlags(t, b, false)
	fake, cfg := newFakeNumina(t)
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil || fake.count() != 0 || len(chargeStates(t, b)) != 0 {
		t.Fatal("sync ran with the gate off", err)
	}
	for _, field := range []string{"extra", "collection"} {
		bad := url.Values{}
		for k, v := range f {
			bad[k] = v
		}
		if field == "extra" {
			bad.Set("amount", "1")
		} else {
			bad.Add("collection", "card")
		}
		billingFlags(t, b, true)
		if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/orders", bad, b.site.URL); status != 400 {
			t.Fatalf("forged %s admitted: %d", field, status)
		}
	}
}

// A Numina key that failed its startup credential check withholds the invoice
// path even with its gate on: no order form, no order and no sync. The rest of
// the portal keeps serving.
func TestInvoiceBillingStaysClosedWhileNuminaIsWithheld(t *testing.T) {
	b := billingFixture(t)
	f := orderForm(t, b, "en")
	billingFlags(t, b, true)
	if status, body, _ := b.request("GET", "/portal/requests/"+proposalRequestID, nil, ""); status != 200 || !strings.Contains(body, "portal-order") {
		t.Fatalf("the open gate did not show the order form: %d", status)
	}
	b.svc.WithholdInvoiceBilling()
	status, body, _ := b.request("GET", "/portal/requests/"+proposalRequestID, nil, "")
	if status != 200 || strings.Contains(body, "portal-order") {
		t.Fatalf("withheld invoice billing showed the order form or stopped serving: %d", status)
	}
	if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/orders", f, b.site.URL); status != 404 {
		t.Fatalf("withheld invoice billing admitted an order: %d", status)
	}
	fake, cfg := newFakeNumina(t)
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil || fake.count() != 0 || len(chargeStates(t, b)) != 0 {
		t.Fatal("sync ran while invoice billing was withheld", err)
	}
}

// TestInvoiceBillingMigrationKeepsHistoryAndPrivileges proves v16 replays after
// unchanged v1–v15 and that the runtime cannot rewrite orders or contacts.
func TestInvoiceBillingMigrationKeepsHistoryAndPrivileges(t *testing.T) {
	b := billingFixture(t)
	placeInvoiceOrder(t, b)
	for _, statement := range []string{`UPDATE portal_orders SET collection='card'`, `DELETE FROM portal_orders`, `UPDATE portal_numina_contacts SET contact_id='x'`, `DELETE FROM portal_order_charges`} {
		if _, err := b.pool.Exec(b.f.ctx, statement); err == nil {
			t.Fatalf("runtime ran %q", statement)
		}
	}
	migrator := migrationDB(t)
	var before string
	if err := migrator.QueryRow(t.Context(), `SELECT string_agg(version::text||checksum,',' ORDER BY version) FROM portal_schema_version WHERE version<=15`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	rewindOrdersFixture(t, migrator)
	for range 2 {
		if err := Migrate(t.Context(), migrator); err != nil {
			t.Fatal(err)
		}
	}
	var after string
	var tables int
	if err := migrator.QueryRow(t.Context(), `SELECT string_agg(version::text||checksum,',' ORDER BY version) FROM portal_schema_version WHERE version<=15`).Scan(&after); err != nil || after != before {
		t.Fatal("v16 changed earlier checksums", err)
	}
	if err := migrator.QueryRow(t.Context(), `SELECT count(*) FROM pg_tables WHERE tablename IN ('portal_orders','portal_order_charges','portal_numina_contacts')`).Scan(&tables); err != nil || tables != 3 {
		t.Fatal("v16 tables were not recreated", err)
	}
}

// syncNextMonth runs the sync as on the 2nd of next month and returns that month.
func syncNextMonth(t *testing.T, b *browserFixture, cfg InvoiceBilling) string {
	t.Helper()
	cfg.Now = func() time.Time { return firstOfNextMonth(time.Now()).Add(36 * time.Hour) }
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	return firstOfNextMonth(time.Now()).Format("2006-01")
}

// danishOrderFixture places an invoice order for a client whose Numina contact
// the operator has already confirmed as Danish.
func danishOrderFixture(t *testing.T) (*browserFixture, *fakeNumina, InvoiceBilling) {
	t.Helper()
	b := billingFixture(t)
	fake, cfg := newFakeNumina(t)
	placeInvoiceOrder(t, b)
	fake.contacts["contact-dk"] = numina.Contact{ID: "contact-dk", Name: "Fictional Bakery ApS", Email: "client@example.invalid", CountryCode: "DK"}
	return b, fake, cfg
}

// bookedAfterSync runs one pass and returns the booked acceptance charge's
// Numina invoice and whether it counts as sent.
func bookedAfterSync(t *testing.T, b *browserFixture, cfg InvoiceBilling) (string, bool) {
	t.Helper()
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	var reference string
	var sent bool
	if err := b.pool.QueryRow(b.f.ctx, `SELECT provider_ref,sent FROM portal_order_charges WHERE period='acceptance' AND state='booked'`).Scan(&reference, &sent); err != nil {
		t.Fatal("acceptance charge not booked", err)
	}
	return reference, sent
}

// heldForAWrongTotal makes Numina's draft differ from the charge by one minor
// unit and checks that the charge is held, not booked.
func heldForAWrongTotal(t *testing.T, b *browserFixture, fake *fakeNumina, cfg InvoiceBilling) {
	t.Helper()
	fake.totalOffset = 1
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil || chargeStates(t, b)["acceptance"] != "held" || fake.count() != 1 {
		t.Fatal("a draft with a different total was not held", err)
	}
}

// identityOf returns the charge identity the operator page shows for a period.
func identityOf(t *testing.T, b *browserFixture, period string) string {
	t.Helper()
	var identity string
	if err := b.pool.QueryRow(b.f.ctx, `SELECT identity FROM portal_order_charges WHERE period=$1`, period).Scan(&identity); err != nil {
		t.Fatal(err)
	}
	return identity
}

// TestInvoiceBillingAdoptsTheOperatorsInvoiceForAHeldCharge covers a customer
// outside Denmark: the operator invoices by hand with the charge identity in
// the memo, and the portal follows that invoice instead of creating another.
func TestInvoiceBillingAdoptsTheOperatorsInvoiceForAHeldCharge(t *testing.T) {
	b := billingFixture(t)
	fake, cfg := newFakeNumina(t)
	placeInvoiceOrder(t, b)
	fake.contacts["contact-se"] = numina.Contact{ID: "contact-se", Name: "Old Bakery Name AB", Email: "client@example.invalid", CountryCode: "SE"}
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil || chargeStates(t, b)["acceptance"] != "held" || fake.contactCreates != 0 {
		t.Fatalf("foreign customer not held, or the contact was not found by email: %v", err)
	}
	// A draft the operator started with Danish VAT is not booked for a
	// customer outside Denmark.
	fake.mu.Lock()
	fake.invoices["draft-1"] = &fakeInvoice{Invoice: numina.Invoice{ID: "draft-1", Type: "invoice", Status: "draft", ContactID: "contact-se", Currency: "DKK", Total: numina.Amount(299500), Memo: "Portal reference: " + identityOf(t, b, "acceptance")}}
	fake.mu.Unlock()
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil || chargeStates(t, b)["acceptance"] != "held" || fake.invoices["draft-1"].Booked {
		t.Fatal("a draft for a customer outside Denmark was booked", err)
	}
	total := numina.Amount(299500)
	booked, open := 7, "open"
	fake.mu.Lock()
	fake.invoices["manual-1"] = &fakeInvoice{Booked: true, Invoice: numina.Invoice{ID: "manual-1", Type: "invoice", Status: "sent", ContactID: "contact-se", InvoiceNumber: &booked, PaymentState: &open, OutstandingBalance: &total, Total: total, Currency: "DKK", Memo: "Portal reference: " + identityOf(t, b, "acceptance")}}
	fake.invoices["credit-1"] = &fakeInvoice{Invoice: numina.Invoice{ID: "credit-1", Type: "creditNote", Status: "sent", ContactID: "contact-se", Memo: "Portal reference: " + identityOf(t, b, "acceptance")}}
	fake.failGetInvoice = true
	fake.mu.Unlock()
	// Adoption records that the operator sends this invoice, so reading it
	// failing right after cannot make a retry send it.
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err == nil {
		t.Fatal("a failed invoice read was not reported")
	}
	if reference, sent := bookedAfterSync(t, b, cfg); reference != "manual-1" || !sent || fake.sends != 0 || fake.count() != 3 {
		t.Fatalf("hand-made invoice not adopted (or a credit note was, or it was re-sent): %q", reference)
	}
	fake.pay("paid", "0")
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil || chargeStates(t, b)["acceptance"] != "settled" {
		t.Fatal("adopted invoice was not followed to settlement", err)
	}
}

// TestInvoiceBillingBooksOnlyExactTotalsWhileTheGateIsOpen covers a draft whose
// total differs from the charge, two contacts sharing an email, and the gate
// closing between creating a draft and booking it.
func TestInvoiceBillingBooksOnlyExactTotalsWhileTheGateIsOpen(t *testing.T) {
	b := billingFixture(t)
	fake, cfg := newFakeNumina(t)
	placeInvoiceOrder(t, b)
	fake.contacts["c1"] = numina.Contact{ID: "c1", Name: "A", Email: "CLIENT@example.invalid", CountryCode: "DK"}
	fake.contacts["c2"] = numina.Contact{ID: "c2", Name: "B", Email: "client@example.invalid", CountryCode: "DK"}
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil || chargeStates(t, b)["acceptance"] != "held" || fake.count() != 0 {
		t.Fatal("ambiguous Numina contacts were not held", err)
	}
	delete(fake.contacts, "c2")
	heldForAWrongTotal(t, b, fake, cfg)
	for _, inv := range fake.invoices {
		if inv.Booked {
			t.Fatal("a draft with a different total was booked")
		}
		inv.Total, inv.Currency = numina.Amount(299500), "EUR"
	}
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil || chargeStates(t, b)["acceptance"] != "held" {
		t.Fatal("a draft in another currency was not held", err)
	}
	for _, inv := range fake.invoices {
		inv.Currency = "DKK"
	}
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil || chargeStates(t, b)["acceptance"] != "booked" || fake.count() != 1 {
		t.Fatal("a corrected draft was not booked", err)
	}
	// Next month the gate closes while Numina creates the draft.
	fake.totalOffset = 0
	fake.onCreate = func() { billingFlags(t, b, false) }
	month := syncNextMonth(t, b, cfg)
	for _, inv := range fake.invoices {
		if strings.HasSuffix(inv.Memo, month) && (inv.Booked || chargeStates(t, b)[month] != "pending") {
			t.Fatal("the closed gate did not stop booking after creation")
		}
	}
	if fake.sends != 1 {
		t.Fatal("the closed gate did not stop sending")
	}
}

// TestInvoiceBillingFollowsTheOperatorsReplacementInvoice covers a draft held
// for its total: the operator issues a correct invoice by hand with the charge
// identity, and the portal follows it without creating another.
func TestInvoiceBillingFollowsTheOperatorsReplacementInvoice(t *testing.T) {
	b, fake, cfg := danishOrderFixture(t)
	heldForAWrongTotal(t, b, fake, cfg)
	total, open, number := numina.Amount(299500), "open", 9
	fake.mu.Lock()
	fake.invoices["manual-2"] = &fakeInvoice{Booked: true, Invoice: numina.Invoice{ID: "manual-2", Type: "invoice", Status: "sent", ContactID: "contact-dk", Currency: "DKK", InvoiceNumber: &number, PaymentState: &open, OutstandingBalance: &total, Total: total, Memo: "Portal reference: " + identityOf(t, b, "acceptance")}}
	fake.mu.Unlock()
	if reference, sent := bookedAfterSync(t, b, cfg); reference != "manual-2" || !sent || fake.sends != 0 || fake.count() != 2 {
		t.Fatalf("the replacement invoice was not followed: %q", reference)
	}
	fake.pay("paid", "0")
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil || chargeStates(t, b)["acceptance"] != "settled" {
		t.Fatal("the replacement invoice was not followed to settlement", err)
	}
}

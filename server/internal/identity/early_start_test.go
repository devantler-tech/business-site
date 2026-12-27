package identity

// cspell:words projekter

import (
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

const (
	completionPath = "/portal/operator/requests/" + proposalRequestID + "/order-completion"
	settlementPath = "/portal/operator/requests/" + proposalRequestID + "/withdrawal-settlement"
)

// placeDeferredOrder loads an order with the start timing accepted before
// checkout required an express request for new projects.
func placeDeferredOrder(t *testing.T, b *browserFixture) {
	t.Helper()
	placeInvoiceOrder(t, b)
	fixtureExec(t, migrationDB(t), `UPDATE portal_orders SET early_start_at=NULL WHERE request_id=$1`, proposalRequestID)
}

// paidInvoiceOrder settles the order's acceptance invoice at Numina.
func paidInvoiceOrder(t *testing.T, b *browserFixture, fake *fakeNumina, cfg InvoiceBilling) {
	t.Helper()
	for _, step := range []func(){func() {}, fake.confirmDenmark} {
		step()
		if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil {
			t.Fatal(err)
		}
	}
	fake.pay("paid", "0")
	if err := b.svc.SyncInvoiceBilling(t.Context(), cfg); err != nil || chargeStates(t, b)["acceptance"] != "settled" {
		t.Fatal("acceptance invoice not paid", err)
	}
}

// withdrawnPaidEarlyStart places a paid early-start invoice order and withdraws
// from it, returning the client's session.
func withdrawnPaidEarlyStart(t *testing.T) (*browserFixture, *http.Client) {
	t.Helper()
	b := billingFixture(t)
	fake, cfg := newFakeNumina(t)
	placeInvoiceOrder(t, b)
	paidInvoiceOrder(t, b, fake, cfg)
	withdraw(t, b)
	return b, b.client
}

// operatorOrderForm signs an operator in and returns the session with the
// operator page and a form for its order actions.
func operatorOrderForm(t *testing.T, b *browserFixture, subject string) (*http.Client, string, url.Values) {
	t.Helper()
	triageSignIn(t, b, subject, "operator-workspace", "operator")
	status, body, _ := b.request("GET", "/portal/operator/requests/"+proposalRequestID+"?lang=en", nil, "")
	csrf := csrfInput.FindStringSubmatch(body)
	if status != 200 || len(csrf) != 2 {
		t.Fatalf("operator page unavailable: %d", status)
	}
	return b.client, body, url.Values{"csrf_token": {html.UnescapeString(csrf[1])}, "lang": {"en"}, "order": {orderID(t, b)}}
}

// TestOrderRecordsTheEarlyStartRequest requires an explicit customer action
// and dates it with the order. A retry cannot change the request.
func TestOrderRecordsTheEarlyStartRequest(t *testing.T) {
	b := billingFixture(t)
	path := "/portal/requests/" + proposalRequestID
	for lang, label := range map[string]string{
		"en": "I ask for work to begin right away, before the withdrawal period ends",
		"da": "Jeg beder om, at arbejdet begynder med det samme, inden fortrydelsesfristens udløb",
	} {
		_, body, _ := b.request("GET", path+"?lang="+lang, nil, "")
		if !strings.Contains(body, `<input id="early-start" type="checkbox" name="early_start" value="yes" required aria-describedby="project-start-reason project-start-withdrawal">`) || !strings.Contains(body, `<form class="project-order-form" data-consent `) || !strings.Contains(body, `<p data-consent-hint hidden>`) || !strings.Contains(body, label) {
			t.Fatalf("the %s order form lacks a required, unchecked request to start", lang)
		}
		reason := map[string]string{
			"en": "I only take projects where work can start right away",
			"da": "Jeg tager kun projekter, hvor arbejdet kan begynde med det samme",
		}[lang]
		if at := strings.Index(body, reason); at < 0 || at > strings.Index(body, `<input id="early-start"`) {
			t.Fatalf("the %s order form does not explain the immediate start before asking for it", lang)
		}
	}
	bad := orderForm(t, b, "en")
	bad.Del("early_start")
	if status, body, _ := b.request("POST", path+"/orders", bad, b.site.URL); status != 409 || !strings.Contains(body, "Confirm that you want work to begin right away, before the withdrawal period ends") {
		t.Fatalf("an order without the express request was admitted or did not explain how to continue: %d", status)
	}
	var count int
	if err := b.pool.QueryRow(b.f.ctx, `SELECT count(*) FROM portal_orders`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("missing request left %d orders: %v", count, err)
	}
	bad.Set("early_start", "on")
	if status, _, _ := b.request("POST", path+"/orders", bad, b.site.URL); status != 400 {
		t.Fatalf("an unknown early-start value was admitted: %d", status)
	}
	placeInvoiceOrder(t, b)
	var same bool
	if err := b.pool.QueryRow(b.f.ctx, `SELECT early_start_at=placed_at FROM portal_orders`).Scan(&same); err != nil || !same {
		t.Fatal("the early-start request is not dated with the order", err)
	}
	if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/orders", orderRetry(t, b), b.site.URL); status != 409 {
		t.Fatalf("a retry without the early-start request was admitted: %d", status)
	}
	if body := receipt(t, b, "en"); !strings.Contains(body, "you asked for work to begin right away, before the withdrawal period ends.") ||
		!strings.Contains(body, "You pay for the work done until you withdraw") ||
		!strings.Contains(body, "We refund the remaining amount "+withdrawalRefundTiming) {
		t.Fatal("the receipt does not confirm the early-start request and explain the proportional refund")
	}
}

// TestOrderRequiresAcceptedTerms admits no order without the customer's own
// consent to the terms, whatever the browser sends.
func TestOrderRequiresAcceptedTerms(t *testing.T) {
	b := billingFixture(t)
	path := "/portal/requests/" + proposalRequestID
	for lang, label := range map[string]string{"en": "I accept the agreement terms", "da": "Jeg accepterer aftalebetingelserne"} {
		_, body, _ := b.request("GET", path+"?lang="+lang, nil, "")
		if !strings.Contains(body, `<input id="terms-accepted" type="checkbox" name="terms_accepted" value="yes" required>`) || !strings.Contains(body, label) {
			t.Fatalf("the %s order form lacks a required, unchecked consent to the terms", lang)
		}
	}
	form := orderForm(t, b, "en")
	form.Del("terms_accepted")
	if status, body, _ := b.request("POST", path+"/orders", form, b.site.URL); status != 409 || !strings.Contains(body, "Accept the agreement terms before placing your order") {
		t.Fatalf("an order without the consent was admitted or did not explain how to continue: %d", status)
	}
	form.Set("terms_accepted", "on")
	if status, _, _ := b.request("POST", path+"/orders", form, b.site.URL); status != 400 {
		t.Fatalf("an unknown consent value was admitted: %d", status)
	}
	var count int
	if err := b.pool.QueryRow(b.f.ctx, `SELECT count(*) FROM portal_orders`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("missing consent left %d orders: %v", count, err)
	}
}

// orderRetry repeats the placed order with the same acceptance and path but
// without the early-start request.
func orderRetry(t *testing.T, b *browserFixture) url.Values {
	t.Helper()
	_, f := receiptOrderForm(t, b, "en")
	var acceptance string
	if err := b.pool.QueryRow(b.f.ctx, `SELECT acceptance_id FROM portal_orders`).Scan(&acceptance); err != nil {
		t.Fatal(err)
	}
	return url.Values{"csrf_token": f["csrf_token"], "lang": {"en"}, "acceptance": {acceptance}, "collection": {"invoice"}}
}

const withdrawalRefundTiming = "without undue delay and within 14 days of receiving your withdrawal, using the original payment method"

// TestOrderWithoutEarlyStartWaits starts no work within the withdrawal period
// and promises a full refund on withdrawal.
func TestOrderWithoutEarlyStartWaits(t *testing.T) {
	b := billingFixture(t)
	placeDeferredOrder(t, b)
	if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/orders", orderRetry(t, b), b.site.URL); status != 303 {
		t.Fatalf("a historic deferred order could not be retried: %d", status)
	}
	var early bool
	if err := b.pool.QueryRow(b.f.ctx, `SELECT early_start_at IS NOT NULL FROM portal_orders`).Scan(&early); err != nil || early {
		t.Fatal("an early start was recorded without the client's request", err)
	}
	if body := receipt(t, b, "en"); !strings.Contains(body, "Work begins after the withdrawal period ends") ||
		!strings.Contains(body, "We refund what you paid "+withdrawalRefundTiming) ||
		strings.Contains(body, "You pay for the work done until you withdraw") {
		t.Fatal("the receipt does not explain the deferred start and full refund")
	}
	_, body, f := operatorOrderForm(t, b, "waiting-operator")
	if !strings.Contains(body, "No early start: work may begin after the withdrawal period ends") || strings.Contains(body, "Mark the whole project complete") {
		t.Fatal("the operator page does not show that work waits")
	}
	if status, _, _ := b.request("POST", completionPath, f, b.site.URL); status != 409 {
		t.Fatalf("work without an early start was marked finished: %d", status)
	}
}

// TestEarlyStartWithdrawalSettlement records what the client owes for the work
// done before withdrawing, and refunds the rest.
func TestEarlyStartWithdrawalSettlement(t *testing.T) {
	b, client := withdrawnPaidEarlyStart(t)
	if body := receipt(t, b, "en"); !strings.Contains(body, "You pay for the work done until you withdrew") {
		t.Fatal("the receipt does not say the work done is paid for")
	}
	_, body, f := operatorOrderForm(t, b, "settling-operator")
	if !strings.Contains(body, `name="owed_dkk"`) || !strings.Contains(body, `max="3094"`) || !strings.Contains(body, "refund only what was paid beyond it") {
		t.Fatal("the operator page offers no settlement up to the agreed amounts")
	}
	for name, owed := range map[string]string{"negative": "-1", "decimal": "10.5", "leading zero": "01"} {
		g := url.Values{}
		copyForm(g, f)
		g.Set("owed_dkk", owed)
		if status, _, _ := b.request("POST", settlementPath, g, b.site.URL); status != 400 {
			t.Fatalf("%s amount admitted: %d", name, status)
		}
	}
	over := url.Values{}
	copyForm(over, f)
	over.Set("owed_dkk", "3095")
	if status, _, _ := b.request("POST", settlementPath, over, b.site.URL); status != 409 {
		t.Fatalf("more than the agreed amounts admitted: %d", status)
	}
	f.Set("owed_dkk", "1000")
	for range 2 {
		if status, _, _ := b.request("POST", settlementPath, f, b.site.URL); status != 303 {
			t.Fatalf("settlement or retry refused: %d", status)
		}
	}
	f.Set("owed_dkk", "1200")
	if status, _, _ := b.request("POST", settlementPath, f, b.site.URL); status != 409 {
		t.Fatalf("a different settlement admitted: %d", status)
	}
	if _, body, _ := b.request("GET", "/portal/operator/requests/"+proposalRequestID+"?lang=en", nil, ""); !strings.Contains(body, "The client owes 1,000 DKK for the work done.") || strings.Contains(body, `name="owed_dkk"`) {
		t.Fatal("the operator page does not show the settlement")
	}
	b.client = client
	if body := receipt(t, b, "da"); !strings.Contains(body, "Du betaler 1.000 DKK for det udførte arbejde; resten tilbagebetales uden unødig forsinkelse") {
		t.Fatal("the receipt does not show the amount owed and the refund")
	}
}

// TestEarlyStartSettlementCoveringThePayment refunds nothing when the work done
// costs what was paid.
func TestEarlyStartSettlementCoveringThePayment(t *testing.T) {
	b, client := withdrawnPaidEarlyStart(t)
	_, _, f := operatorOrderForm(t, b, "covering-operator")
	f.Set("owed_dkk", "2995")
	if status, _, _ := b.request("POST", settlementPath, f, b.site.URL); status != 303 {
		t.Fatalf("settlement refused: %d", status)
	}
	b.client = client
	if body := receipt(t, b, "en"); !strings.Contains(body, "You pay 2,995 DKK for the work done.") || strings.Contains(body, "the rest is refunded") {
		t.Fatal("the receipt promises a refund of nothing")
	}
}

// TestEarlyStartCompletionEndsTheRight ends the right of withdrawal once the
// early-started work is marked completely finished, unless the order also has
// monthly services, which are not finished with the project.
func TestEarlyStartCompletionEndsTheRight(t *testing.T) {
	b := billingFixture(t)
	placeInvoiceOrder(t, b)
	client := b.client
	f := withdrawalForm(t, b, "en")
	_, body, g := operatorOrderForm(t, b, "completing-operator")
	if !strings.Contains(body, "The client asked for work to begin within the withdrawal period") || !strings.Contains(body, "Mark the whole project complete") {
		t.Fatal("the operator page does not offer to mark the work finished")
	}
	if strings.Contains(body, "the client ordered with the project then starts") {
		t.Error("the operator page announces a Pace that the client did not order")
	}
	if status, _, _ := b.request("POST", completionPath, g, b.site.URL); status != 409 || !strings.Contains(body, `name="final_decision" value="yes" required`) {
		t.Fatalf("the work was completed without the client's approval or a final decision: %d", status)
	}
	g.Set("final_decision", "yes")
	for range 2 {
		if status, _, _ := b.request("POST", completionPath, g, b.site.URL); status != 303 {
			t.Fatalf("completion or retry refused: %d", status)
		}
	}
	b.client = client
	if body := receipt(t, b, "da"); strings.Contains(body, "Fortrydelsesretten ophørte den") || !strings.Contains(body, "Bekræft fortrydelse") {
		t.Fatal("a finished project took away the right to withdraw from hosting")
	}
	fixtureExec(t, migrationDB(t), `UPDATE portal_orders SET monthly_minor=0`)
	if body := receipt(t, b, "da"); !strings.Contains(body, "Fortrydelsesretten ophørte den") || strings.Contains(body, "Bekræft fortrydelse") {
		t.Fatal("the receipt still offers the withdrawal")
	}
	fixtureExec(t, migrationDB(t), `UPDATE portal_order_completions SET completed_at='2027-07-05T22:30:00Z'`)
	if body := receipt(t, b, "da"); !strings.Contains(body, "Fortrydelsesretten ophørte den 2027-07-06,") {
		t.Error("the page does not name the Danish day on which the right of withdrawal ended")
	}
	if status, _, _ := b.request("POST", withdrawalPath, f, b.site.URL); status != 409 {
		t.Fatalf("a withdrawal after the work was finished was admitted: %d", status)
	}
	fixtureExec(t, migrationDB(t), `UPDATE portal_orders SET monthly_minor=9900`)
	if status, _, _ := b.request("POST", withdrawalPath, f, b.site.URL); status != 303 {
		t.Fatalf("a withdrawal from hosting after the project was finished returned %d", status)
	}
	if body := operatorFixturePage(t, b); !strings.Contains(body, "completely finished on 2027-07-06") {
		t.Error("the operator page names another day for the finished work than the customer page")
	}
}

// TestWithdrawalWithoutEarlyStartOwesNothing offers no settlement: the client
// gets back everything they paid.
func TestWithdrawalWithoutEarlyStartOwesNothing(t *testing.T) {
	b := billingFixture(t)
	placeDeferredOrder(t, b)
	withdraw(t, b)
	_, body, f := operatorOrderForm(t, b, "refunding-operator")
	if strings.Contains(body, `name="owed_dkk"`) {
		t.Fatal("the operator page offers a settlement without an early start")
	}
	f.Set("owed_dkk", "100")
	if status, _, _ := b.request("POST", settlementPath, f, b.site.URL); status != 409 {
		t.Fatalf("a settlement without an early start was admitted: %d", status)
	}
}

// TestPrivateCardRestartKeepsTheEarlyStartRequest lets a client whose payment
// session closed start the payment again without changing their request to
// start early.
func TestPrivateCardRestartKeepsTheEarlyStartRequest(t *testing.T) {
	b, fake := cardOrderFixture(t, 299500, 0)
	order, _ := orderFormFields(t, b, "en")
	order.Set("collection", "card")
	order.Set("early_start", "yes")
	if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/orders", order, b.site.URL); status != 303 {
		t.Fatalf("early-start card order refused: %d", status)
	}
	if sendEvent(t, b, "evt_expired", "checkout.session.expired", map[string]any{"id": "cs_test_1", "mode": "payment", "payment_status": "unpaid", "amount_total": 299500, "currency": "dkk"}, webhookSecret) != 200 {
		t.Fatal("expiry refused")
	}
	if body := receipt(t, b, "en"); !strings.Contains(body, `name="collection" value="card"><input type="hidden" name="early_start" value="yes">`) {
		t.Fatal("the restart form drops the early-start request")
	}
	if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/orders", order, b.site.URL); status != 303 || len(fake.sessions()) != 2 {
		t.Fatalf("restart with the same request refused: %d", status)
	}
}

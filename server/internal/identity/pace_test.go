package identity

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// newRequestForm reads the client's new-request form, filled in.
func newRequestForm(t *testing.T, b *browserFixture, title string) url.Values {
	t.Helper()
	status, body, _ := b.request("GET", "/portal/requests/new?lang=en", nil, "")
	csrf := csrfInput.FindStringSubmatch(body)
	key := regexp.MustCompile(`name="submission_key" value="([A-Z2-7]{26})"`).FindStringSubmatch(body)
	if status != 200 || len(csrf) != 2 || len(key) != 2 {
		t.Fatalf("no new-request form: %d", status)
	}
	return url.Values{"csrf_token": {html.UnescapeString(csrf[1])}, "lang": {"en"}, "submission_key": {key[1]}, "product": {"app"}, "title": {title}, "brief": {"A fictional feature request."}}
}

// newRequest submits the client's new-request form and returns its status.
func newRequest(t *testing.T, b *browserFixture, title string) (int, string) {
	t.Helper()
	status, body, _ := b.request("POST", "/portal/requests", newRequestForm(t, b, title), b.site.URL)
	return status, body
}

// orderPace places the form's order and gives it one pace, as an order placed
// while Pace started with the order.
func orderPace(t *testing.T, b *browserFixture, f url.Values, pace string) {
	t.Helper()
	if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/orders", f, b.site.URL); status != 303 {
		t.Fatalf("the order returned %d", status)
	}
	offer, ok := findAddon(pace)
	if !ok || offer.Tier == "" {
		t.Fatalf("%s is no Pace add-on", pace)
	}
	fixtureExec(t, migrationDB(t), `WITH paid AS (UPDATE portal_orders SET monthly_minor=monthly_minor+$3 WHERE request_id=$1 RETURNING id)
 INSERT INTO portal_order_addons(order_id,addon_id,kind,quantity,unit_minor) SELECT id,$2,'monthly',1,$3 FROM paid`,
		proposalRequestID, pace, offer.Price*100)
}

// completeFixtureOrder records the operator's completion of the fixture project.
func completeFixtureOrder(t *testing.T) {
	t.Helper()
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_order_completions(order_id,operator_issuer,operator_subject)
 SELECT id,'https://fixture.invalid','completing-operator' FROM portal_orders WHERE request_id=$1`, proposalRequestID)
}

// paceClient is a hosting client whose order includes Fast Pace.
func paceClient(t *testing.T) *browserFixture {
	t.Helper()
	b := billingFixture(t)
	orderPace(t, b, orderForm(t, b, "en"), "pace-fast")
	return b
}

// TestFairUseOneRequestInProgress gives a hosting client with a pace one
// request in progress at a time: the next waits until the operator marks the
// current one finished, and the operator sees the client's pace.
func TestFairUseOneRequestInProgress(t *testing.T) {
	b := paceClient(t)
	if status, body := newRequest(t, b, "Fictional second request"); status != 409 || !strings.Contains(body, "You already have a request in progress.") {
		t.Fatalf("a second request in progress was admitted: %d", status)
	}
	client := b.client
	triageSignIn(t, b, "fair-use-operator", "operator-workspace", "operator")
	path := "/portal/operator/requests/" + proposalRequestID
	if status, page, _ := b.request("GET", path+"?lang=da", nil, ""); status != 200 || !strings.Contains(page, "Pace: Fast · åben forespørgsel</p>") {
		t.Fatalf("the Danish offer page does not identify the open project request: %d", status)
	}
	_, page, _ := b.request("GET", path+"?lang=en", nil, "")
	review := mustPage(t, b, path+"?lang=en&end=request")
	csrf := csrfInput.FindStringSubmatch(review)
	if len(csrf) != 2 || !strings.Contains(page, "Pace: Fast · open project request</p>") || !strings.Contains(review, "It changes neither the order nor the payment.") || !strings.Contains(review, ">Close request</button>") {
		t.Fatal("the operator does not see the client's pace, open project request, and finish action")
	}
	finished := url.Values{"csrf_token": {html.UnescapeString(csrf[1])}, "lang": {"en"}, "confirmation": {"yes"}}
	for range 2 {
		if status, _, _ := b.request("POST", "/portal/operator/requests/"+proposalRequestID+"/finished", finished, b.site.URL); status != 303 {
			t.Fatalf("marking the request finished=%d", status)
		}
	}
	if _, page, _ = b.request("GET", path+"?lang=en", nil, ""); !strings.Contains(page, "this request was closed on") || strings.Contains(page, "end=request") {
		t.Fatal("the finished request is not shown as finished")
	}
	// Half past midnight on 6 January in Denmark is still 5 January in UTC.
	fixtureExec(t, migrationDB(t), `UPDATE portal_request_closures SET closed_at='2027-01-05T23:30:00Z'`)
	if _, page, _ = b.request("GET", path+"?lang=en", nil, ""); !strings.Contains(page, `">2027-01-06</time>`) {
		t.Error("the page does not name the Danish day on which the request was closed")
	}
	b.client = client
	if status, _ := newRequest(t, b, "Fictional second request"); status != 303 {
		t.Fatalf("the next request was refused after the first finished: %d", status)
	}
	if status, _ := newRequest(t, b, "Fictional third request"); status != 409 {
		t.Fatalf("a third request was admitted while the second is in progress: %d", status)
	}
}

// TestInvoiceAndCardPaces keeps an order that already includes Pace at its
// decided price: both payment paths charge exactly it, a retry keeps it, a
// withdrawal ends it, and the operator sees it in both languages. New customer
// orders keep Pace out of their price; see TestCheckoutPace.
func TestInvoiceAndCardPaces(t *testing.T) {
	for _, pace := range []struct {
		tier, title string
		price       int64
	}{{"slow", "Slow Pace", 500}, {"medium", "Medium Pace", 1500}, {"fast", "Fast Pace", 3000}} {
		value := fmt.Sprintf("pace-%s:1:%d", pace.tier, pace.price)
		t.Run("invoice "+pace.tier, func(t *testing.T) {
			b := billingFixture(t)
			f := orderForm(t, b, "en")
			place := func() int {
				status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/orders", f, b.site.URL)
				return status
			}
			f.Set("addon", value)
			if status := place(); status != 409 {
				t.Fatalf("Pace without the request to start it returned %d", status)
			}
			f.Del("addon")
			orderPace(t, b, f, "pace-"+pace.tier)
			f.Set("addon", value)
			if status := place(); status != 303 {
				t.Fatalf("a retry of an order with Pace returned %d", status)
			}
			var order string
			var monthly int64
			if err := b.pool.QueryRow(b.f.ctx, `SELECT id,monthly_minor FROM portal_orders`).Scan(&order, &monthly); err != nil || monthly != 9900+pace.price*100 {
				t.Fatalf("monthly price=%d %v", monthly, err)
			}
			_, cfg := newFakeNumina(t)
			items, err := b.svc.invoiceItems(t.Context(), cfg, billingCharge{Order: billingOrder{ID: order, Scope: "Fictional scope"}, Period: "2026-12", GrossMinor: monthly})
			if err != nil || len(items) != 2 || items[1].Description != pace.title+" (månedligt)" || items[1].UnitPrice.String() != fmt.Sprintf("%d.00", pace.price*4/5) {
				t.Fatalf("the monthly invoice does not charge the pace: %+v %v", items, err)
			}
			if got, err := clientPace(b.f.ctx, b.pool, "private-client-key", time.Now()); err != nil || got != pace.tier {
				t.Fatalf("pace=%q %v", got, err)
			}
			client := b.client
			triageSignIn(t, b, "pace-operator", "operator-workspace", "operator")
			for lang, label := range map[string]string{"en": "Pace: ", "da": "Pace: "} {
				if _, page, _ := b.request("GET", "/portal/operator/requests/"+proposalRequestID+"?lang="+lang, nil, ""); !strings.Contains(page, label+strings.TrimSuffix(pace.title, " Pace")+" · ") {
					t.Fatalf("the operator does not see the pace in %s", lang)
				}
			}
			b.client = client
			if _, err := migrationDB(t).Exec(b.f.ctx, `INSERT INTO portal_order_withdrawals(order_id,client_issuer,client_subject) SELECT id,client_issuer,client_subject FROM portal_orders`); err != nil {
				t.Fatal(err)
			}
			if got, err := clientPace(b.f.ctx, b.pool, "private-client-key", time.Now()); err != nil || got != "" {
				t.Fatalf("a withdrawn order kept its pace: %q %v", got, err)
			}
			if status, _ := newRequest(t, b, "Fictional request without hosting"); status != 303 {
				t.Fatalf("a client without hosting was held to one request: %d", status)
			}
		})
		t.Run("card "+pace.tier, func(t *testing.T) {
			b, fake := cardOrderFixture(t, 600000, 30000)
			f, _ := launchOrderForm(t, b, "en", "card")
			orderPace(t, b, f, "pace-"+pace.tier)
			// A replacement payment page for the order charges its Pace.
			fixtureExec(t, migrationDB(t), `DELETE FROM portal_card_checkouts`)
			f.Set("addon", value)
			if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/orders", f, b.site.URL); status != 303 {
				t.Fatalf("restarting the card payment returned %d", status)
			}
			charged := false
			for _, s := range fake.sessions() {
				if s.Get("mode") == "payment" && s.Has("line_items[1][quantity]") {
					t.Fatalf("a monthly pace was charged once: %v", s)
				}
				if s.Get("mode") == "subscription" {
					charged = s.Get("line_items[1][price_data][unit_amount]") == strconv.FormatInt(pace.price*100, 10) && s.Get("line_items[1][price_data][product_data][name]") == pace.title+" (monthly)"
				}
			}
			if !charged {
				t.Fatal("the subscription does not charge the pace")
			}
		})
	}
}

// TestInvoicePaceServedFirst takes the first served pace when a client's orders
// hold several, and none when there is none.
func TestInvoicePaceServedFirst(t *testing.T) {
	b := billingFixture(t)
	orderPace(t, b, orderForm(t, b, "en"), "pace-slow")
	db := migrationDB(t)
	for _, add := range []struct{ id, want string }{{"", "slow"}, {"pace-fast", "fast"}, {"pace-medium", "fast"}} {
		if add.id != "" {
			if _, err := db.Exec(b.f.ctx, `INSERT INTO portal_order_addons(order_id,addon_id,kind,quantity,unit_minor) SELECT id,$1,'monthly',1,100000 FROM portal_orders`, add.id); err != nil {
				t.Fatal(err)
			}
		}
		if got, err := clientPace(b.f.ctx, b.pool, "private-client-key", time.Now()); err != nil || got != add.want {
			t.Fatalf("after %q the pace is %q, want %q: %v", add.id, got, add.want, err)
		}
	}
	if _, err := db.Exec(b.f.ctx, `DELETE FROM portal_order_addons WHERE addon_id LIKE 'pace-%'`); err != nil {
		t.Fatal(err)
	}
	if got, err := clientPace(b.f.ctx, b.pool, "private-client-key", time.Now()); err != nil || got != "" {
		t.Fatalf("a client without a pace reads %q: %v", got, err)
	}
	triageSignIn(t, b, "pace-operator", "operator-workspace", "operator")
	for lang, want := range map[string]string{"en": "Pace: none", "da": "Pace: ingen"} {
		if _, page, _ := b.request("GET", "/portal/operator/requests/"+proposalRequestID+"?lang="+lang, nil, ""); !strings.Contains(page, want) {
			t.Fatalf("the operator page does not say %q", want)
		}
	}
}

// TestPacesMatchTheCatalogue keeps the served order and the catalogue in step:
// every pace is sold once, for every offering, and costs more than the one
// served after it.
func TestPacesMatchTheCatalogue(t *testing.T) {
	sold := map[string]addonOffer{}
	for _, a := range offerings.Addons {
		if a.Tier != "" {
			if _, repeated := sold[a.Tier]; repeated || a.Kind != "monthly" || a.units() != 1 || len(a.Offerings) != len(offerings.Offerings) {
				t.Fatalf("pace %s is not sold once to every hosted project", a.ID)
			}
			sold[a.Tier] = a
		}
	}
	if len(sold) != len(paces) {
		t.Fatalf("%d paces are sold, want %d", len(sold), len(paces))
	}
	for i := 1; i < len(paces); i++ {
		if sold[paces[i-1]].Price <= sold[paces[i]].Price {
			t.Fatalf("%s Pace is served before %s Pace and costs no more", paces[i-1], paces[i])
		}
	}
}

// TestFairUseKeepsRetries returns a finished request's receipt to a retry of
// its own submission while another request is in progress.
func TestFairUseKeepsRetries(t *testing.T) {
	b := paceClient(t)
	if _, err := migrationDB(t).Exec(b.f.ctx, `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject) VALUES($1,'private-client-key','https://fixture.invalid','fixture-operator')`, proposalRequestID); err != nil {
		t.Fatal(err)
	}
	first := newRequestForm(t, b, "Fictional first request")
	if status, _, _ := b.request("POST", "/portal/requests", first, b.site.URL); status != 303 {
		t.Fatalf("first request=%d", status)
	}
	if _, err := migrationDB(t).Exec(b.f.ctx, `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject) SELECT id,client_id,'https://fixture.invalid','fixture-operator' FROM portal_requests WHERE submission_key=$1`, first.Get("submission_key")); err != nil {
		t.Fatal(err)
	}
	if status, _ := newRequest(t, b, "Fictional second request"); status != 303 {
		t.Fatalf("second request=%d", status)
	}
	if status, _, _ := b.request("POST", "/portal/requests", first, b.site.URL); status != 303 {
		t.Fatalf("the retry of a finished request's submission was held to fair use: %d", status)
	}
}

func TestPaceUsesTheOrderRenewalCutoff(t *testing.T) {
	now := time.Now().UTC()
	cutoff := time.Date(now.Year(), now.Month()+2, 1, 0, 0, 0, 0, time.UTC)
	last := cutoff.AddDate(0, -1, 0)
	for _, tc := range []struct {
		collection string
		beforeUTC  string
	}{
		{collection: "card", beforeUTC: "slow"},
		{collection: "invoice"},
	} {
		t.Run(tc.collection, func(t *testing.T) {
			var b *browserFixture
			var form url.Values
			if tc.collection == "card" {
				b, _ = cardOrderFixture(t, 600000, 30000)
				form, _ = launchOrderForm(t, b, "en", "card")
			} else {
				b = billingFixture(t)
				form = orderForm(t, b, "en")
			}
			orderPace(t, b, form, "pace-slow")
			if _, err := migrationDB(t).Exec(t.Context(), `INSERT INTO portal_order_ends(order_id,last_month,source,operator_issuer,operator_subject)
 SELECT id,$1,'operator','https://fixture.invalid','cutoff-operator' FROM portal_orders`, last); err != nil {
				t.Fatal(err)
			}
			for _, check := range []struct {
				at   time.Time
				want string
			}{
				{cutoff.Add(-3 * time.Hour), "slow"},
				{cutoff.Add(-30 * time.Minute), tc.beforeUTC},
				{cutoff.Add(30 * time.Minute), ""},
			} {
				got, err := clientPace(t.Context(), b.pool, "private-client-key", check.at)
				if err != nil || got != check.want {
					t.Errorf("pace at %s is %q, want %q: %v", check.at, got, check.want, err)
				}
			}
		})
	}
}

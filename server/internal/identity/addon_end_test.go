package identity

import (
	"html"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// addonEndForm reads the receipt's form that ends one add-on.
func addonEndForm(t *testing.T, b *browserFixture, addon string) (url.Values, string) {
	t.Helper()
	status, body, _ := b.request("GET", "/portal/requests/"+proposalRequestID+"?lang=en&end="+addon, nil, "")
	csrf := csrfInput.FindStringSubmatch(body)
	order := regexp.MustCompile(`name="order" value="([A-Z2-7]{26})"><input type="hidden" name="addon" value="` + regexp.QuoteMeta(addon) + `">\s*<input type="hidden" name="billing_review" value="([0-9a-f]{64})"`).FindStringSubmatch(body)
	if status != 200 || len(csrf) != 2 || len(order) != 3 {
		t.Fatalf("the receipt offers no end of %s: %d", addon, status)
	}
	return url.Values{"csrf_token": {html.UnescapeString(csrf[1])}, "lang": {"en"}, "order": {order[1]}, "addon": {addon},
		"billing_review": {order[2]}, "confirmation": {"yes"}}, body
}

func giveHostingNotice(t *testing.T, b *browserFixture, last time.Time) {
	t.Helper()
	client := b.client
	form, _ := operatorEndForm(t, b, "notice-operator")
	if status, _, _ := b.request("POST", orderEndPath, endForm(form, last), b.site.URL); status != 303 {
		t.Fatal("operator notice refused", status)
	}
	b.client = client
}

func TestAddonEndDuringHostingNotice(t *testing.T) {
	b := billingFixtureWithStatistics(t)
	now := currentMonth(time.Now())
	last := now.AddDate(0, 1, 0)
	giveHostingNotice(t, b, last)
	form, page := addonEndForm(t, b, "statistics")
	if !strings.Contains(mustPage(t, b, invoicePacePath+"?lang=en&end=hosting"), ">"+endHostingLabel(now, "en")+"</button>") || !strings.Contains(page, "remaining monthly amount is 99 DKK") {
		t.Fatal("the customer cannot review both choices during notice")
	}
	for range 2 {
		if status, _, h := b.request("POST", invoicePacePath+"/addon-end", form, b.site.URL); status != 303 || strings.Contains(h.Get("Location"), "changed") {
			t.Fatalf("add-on end returned %d, %s", status, h.Get("Location"))
		}
	}
	var saved bool
	if err := b.pool.QueryRow(t.Context(), `SELECT e.last_month=$1 AND e.source='operator' AND a.last_month=$2
 AND a.client_subject=o.client_subject AND a.client_confirmation LIKE '%remaining monthly amount is 99 DKK%'
 FROM portal_order_ends e JOIN portal_addon_ends a USING (order_id) JOIN portal_orders o ON o.id=e.order_id`, last, now).Scan(&saved); err != nil || !saved {
		t.Fatal("the add-on end or original hosting notice was lost", err)
	}
	if gross := monthCharge(t, b, last); gross != 9900 {
		t.Fatalf("last hosting month costs %d, want 9900", gross)
	}
	if da := receipt(t, b, "da"); !strings.Contains(da, "Månedsbeløb fra "+monthPeriod(last)+"</dt><dd>99 DKK") || strings.Contains(da, `end=statistics"`) {
		t.Fatal("the receipt does not reflect the add-on end during notice")
	}
}

// TestAddonEndOnTheInvoicePath ends one monthly add-on where the client
// ordered it: it is billed through this month, later months leave it out, and
// ending Fast Pace drops the client's pace once its last month has passed.
func TestAddonEndOnTheInvoicePath(t *testing.T) {
	b := billingFixture(t)
	f := orderForm(t, b, "en")
	f["addon"] = []string{"statistics:1:75"}
	orderPace(t, b, f, "pace-fast")
	this := currentMonth(time.Now()).Format("2006-01")
	end, body := addonEndForm(t, b, "statistics")
	if !strings.Contains(body, ">End this add-on after "+this+"</button>") {
		t.Fatal("the end form does not name the last billed month")
	}
	path := "/portal/requests/" + proposalRequestID + "/addon-end"
	for range 2 {
		if status, _, _ := b.request("POST", path, end, b.site.URL); status != 303 {
			t.Fatalf("add-on end/retry=%d", status)
		}
	}
	bad := url.Values{}
	copyForm(bad, end)
	bad.Set("addon", "seo")
	if status, _, _ := b.request("POST", path, bad, b.site.URL); status != 409 {
		t.Fatalf("an add-on the order does not bill monthly was ended: %d", status)
	}
	_, receipt, _ := b.request("GET", "/portal/requests/"+proposalRequestID+"?lang=en", nil, "")
	if !strings.Contains(receipt, "Visitor statistics: 75 DKK a month, included above, ended after "+this) || strings.Contains(receipt, `end=statistics"`) {
		t.Fatal("the receipt does not show the ended add-on, or still offers to end it")
	}
	var order string
	if err := b.pool.QueryRow(b.f.ctx, `SELECT id FROM portal_orders`).Scan(&order); err != nil {
		t.Fatal(err)
	}
	addons, err := readOrderAddons(b.f.ctx, b.pool, order)
	if err != nil {
		t.Fatal(err)
	}
	next := currentMonth(time.Now()).AddDate(0, 1, 0).Format("2006-01")
	if this := periodMonthly(317400, addons, this); this != 317400 {
		t.Fatalf("this month charges %d, want the full 3174 DKK", this)
	}
	if later := periodMonthly(317400, addons, next); later != 309900 {
		t.Fatalf("next month charges %d, want 3174 DKK less 75 DKK", later)
	}
	for lang, want := range map[string]string{"en": "<dt>Monthly amount from " + next + "</dt><dd>3,099 DKK</dd>", "da": "<dt>Månedsbeløb fra " + next + "</dt><dd>3.099 DKK</dd>"} {
		if page := mustPage(t, b, "/portal/requests/"+proposalRequestID+"?lang="+lang); strings.Count(page, want) != 1 {
			t.Errorf("%s: the order page does not show the amount from next month", lang)
		}
	}
	_, cfg := newFakeNumina(t)
	items, err := b.svc.invoiceItems(t.Context(), cfg, billingCharge{Order: billingOrder{ID: order, Scope: "Fictional scope"}, Period: next, GrossMinor: 309900})
	if err != nil || len(items) != 2 || items[1].Description != "Fast Pace (månedligt)" {
		t.Fatalf("next month's invoice still lists the ended add-on: %+v %v", items, err)
	}
	// Ending Fast Pace drops the pace after its last month.
	fast, _ := addonEndForm(t, b, "pace-fast")
	if status, _, _ := b.request("POST", path, fast, b.site.URL); status != 303 {
		t.Fatalf("Fast Pace end=%d", status)
	}
	if pace, err := clientPace(b.f.ctx, b.pool, "private-client-key", time.Now()); err != nil || pace != "fast" {
		t.Fatalf("Fast Pace ended before its last month: %q %v", pace, err)
	}
	if _, err := migrationDB(t).Exec(b.f.ctx, `UPDATE portal_addon_ends SET last_month=last_month - interval '1 month'`); err != nil {
		t.Fatal(err)
	}
	if pace, err := clientPace(b.f.ctx, b.pool, "private-client-key", time.Now()); err != nil || pace != "" {
		t.Fatalf("the pace after Fast Pace ended: %q %v", pace, err)
	}
}

// TestAddonEndOnTheCardPath removes the add-on's subscription item before the
// end is recorded, and records nothing while Stripe fails.
func TestAddonEndOnTheCardPath(t *testing.T) {
	b, fake := emailCardOrder(t)
	var marked bool
	for _, s := range fake.sessions() {
		if s.Get("mode") == "subscription" && s.Get("line_items[0][price_data][product_data][metadata][portal_line]") == "order" && s.Get("line_items[1][price_data][product_data][metadata][portal_addon]") == "email" {
			marked = true
		}
	}
	if !marked {
		t.Fatal("the subscription's lines do not name what they charge")
	}
	if sendEvent(t, b, "evt_sub", "checkout.session.completed", map[string]any{"id": "cs_test_2", "mode": "subscription", "payment_status": "no_payment_required", "amount_total": 0, "currency": "dkk", "subscription": "sub_1"}, webhookSecret) != 200 {
		t.Fatal("subscription completion refused")
	}
	fake.mu.Lock()
	fake.items = map[string][]string{"sub_1": {"email"}}
	fake.mu.Unlock()
	end, _ := addonEndForm(t, b, "email")
	path := "/portal/requests/" + proposalRequestID + "/addon-end"
	// A closed card gate never changes the subscription.
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-card-billing"), []any{true, true, true, true, true, true, true, false})
	status, _, _ := b.request("POST", path, end, b.site.URL)
	fake.mu.Lock()
	untouched := len(fake.removed) == 0
	fake.mu.Unlock()
	if status != 403 || !untouched {
		t.Fatalf("an add-on was ended with the card gate closed: %d", status)
	}
	cardFlags(t, b, true)
	// An item that names nothing may be the add-on: nothing is removed, and
	// nothing is confirmed. Then Stripe fails on the client's retry. The
	// client's end still stands, and the operator's page offers to ask Stripe
	// again until it confirms.
	fake.mu.Lock()
	fake.items = map[string][]string{"sub_1": {"email", "untagged"}}
	fake.mu.Unlock()
	if status, _, _ := b.request("POST", path, end, b.site.URL); status != 303 {
		t.Fatalf("an end beside an untagged item=%d", status)
	}
	fake.mu.Lock()
	fake.items = map[string][]string{"sub_1": {"email"}}
	fake.failRemove = true
	untouched = len(fake.removed) == 0
	fake.mu.Unlock()
	if status, _, _ := b.request("POST", path, end, b.site.URL); status != 303 || !untouched {
		t.Fatalf("an end Stripe did not confirm=%d, removed beside an untagged item: %v", status, !untouched)
	}
	var ends, removals int
	if err := b.pool.QueryRow(b.f.ctx, `SELECT (SELECT count(*) FROM portal_addon_ends),(SELECT count(*) FROM portal_addon_removals)`).Scan(&ends, &removals); err != nil || ends != 1 || removals != 0 {
		t.Fatalf("ends=%d removals=%d %v", ends, removals, err)
	}
	client := b.client
	triageSignIn(t, b, "addon-end-operator", "operator-workspace", "operator")
	_, page, _ := b.request("GET", "/portal/operator/requests/"+proposalRequestID+"?lang=en", nil, "")
	csrf := csrfInput.FindStringSubmatch(page)
	if len(csrf) != 2 || !strings.Contains(page, ">Ask Stripe again</button>") {
		t.Fatal("the operator is not offered to ask Stripe again")
	}
	retry := url.Values{"csrf_token": {html.UnescapeString(csrf[1])}, "lang": {"en"}, "order": end["order"]}
	if status, _, _ := b.request("POST", "/portal/operator/requests/"+proposalRequestID+"/addon-removals", retry, b.site.URL); status != 303 {
		t.Fatalf("asking Stripe again=%d", status)
	}
	fake.mu.Lock()
	removed := append([]string(nil), fake.removed...)
	fake.mu.Unlock()
	if err := b.pool.QueryRow(b.f.ctx, `SELECT count(*) FROM portal_addon_removals`).Scan(&removals); err != nil || removals != 1 || len(removed) != 1 || removed[0] != "si_email" {
		t.Fatalf("removals=%d removed=%v %v", removals, removed, err)
	}
	if _, page, _ = b.request("GET", "/portal/operator/requests/"+proposalRequestID+"?lang=en", nil, ""); strings.Contains(page, "Ask Stripe again") {
		t.Fatal("a confirmed removal is still offered again")
	}
	b.client = client
}

// TestAddonEndBeforeTheSubscription ends an add-on while the monthly Checkout
// is still open: the subscription it then creates loses the add-on before the
// event counts as processed, and Stripe's retry converges after a failure.
func TestAddonEndBeforeTheSubscription(t *testing.T) {
	b, fake := emailCardOrder(t)
	end, _ := addonEndForm(t, b, "email")
	path := "/portal/requests/" + proposalRequestID + "/addon-end"
	if status, _, _ := b.request("POST", path, end, b.site.URL); status != 303 {
		t.Fatalf("add-on end before the subscription=%d", status)
	}
	fake.mu.Lock()
	fake.items = map[string][]string{"sub_1": {"email"}}
	fake.failRemove = true
	fake.mu.Unlock()
	completed := map[string]any{"id": "cs_test_2", "mode": "subscription", "payment_status": "no_payment_required", "amount_total": 0, "currency": "dkk", "subscription": "sub_1"}
	if status := sendEvent(t, b, "evt_sub", "checkout.session.completed", completed, webhookSecret); status == 200 {
		t.Fatal("a completion whose ended add-on Stripe still charges was accepted")
	}
	if status := sendEvent(t, b, "evt_sub", "checkout.session.completed", completed, webhookSecret); status != 200 {
		t.Fatalf("Stripe's retry of the completion=%d", status)
	}
	fake.mu.Lock()
	removed, left := append([]string(nil), fake.removed...), len(fake.items["sub_1"])
	fake.mu.Unlock()
	if len(removed) != 1 || removed[0] != "si_email" || left != 0 {
		t.Fatalf("the new subscription kept the ended add-on: removed=%v left=%d", removed, left)
	}
}

// TestAddonEndUsesTheBilledMonth ends a card order's add-on after the UTC
// month Stripe bills, which differs from Copenhagen's for an hour or two on
// the 1st. The receipt offers that month, the end records it, and the
// client's pace counts the add-on through it.
func TestAddonEndUsesTheBilledMonth(t *testing.T) {
	late := time.Date(2026, 11, 30, 23, 30, 0, 0, time.UTC) // 00:30 on 1 December in Copenhagen
	if card, invoice := billingMonth("card", late).Format("2006-01"), billingMonth("invoice", late).Format("2006-01"); card != "2026-11" || invoice != "2026-12" {
		t.Fatalf("card=%s invoice=%s", card, invoice)
	}
	b, _ := emailCardOrder(t)
	db := migrationDB(t)
	if _, err := db.Exec(b.f.ctx, `INSERT INTO portal_order_addons(order_id,addon_id,kind,quantity,unit_minor) SELECT id,'pace-fast','monthly',1,300000 FROM portal_orders`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(b.f.ctx, `INSERT INTO portal_addon_ends(order_id,addon_id,last_month,client_issuer,client_subject) SELECT id,'pace-fast','2026-11-01',client_issuer,client_subject FROM portal_orders`); err != nil {
		t.Fatal(err)
	}
	for now, want := range map[time.Time]string{late: "fast", late.Add(time.Hour): ""} {
		if pace, err := clientPace(b.f.ctx, b.pool, "private-client-key", now); err != nil || pace != want {
			t.Fatalf("pace at %s=%q %v, want %q", now.Format(time.RFC3339), pace, err, want)
		}
	}
}

func TestCardRenewalUsesTheSameUTCMonthAsAddonEnd(t *testing.T) {
	b, _ := emailCardOrder(t)
	order := orderID(t, b)
	var lastMonth time.Time
	if err := b.pool.QueryRow(t.Context(), `SELECT monthly_from FROM portal_orders WHERE id=$1`, order).Scan(&lastMonth); err != nil {
		t.Fatal(err)
	}
	boundary := lastMonth.AddDate(0, 1, 0)
	db := migrationDB(t)
	fixtureExec(t, db, `INSERT INTO portal_addon_ends(order_id,addon_id,last_month,client_issuer,client_subject)
SELECT id,'email',monthly_from,client_issuer,client_subject FROM portal_orders WHERE id=$1`, order)
	completed := map[string]any{"id": "cs_test_2", "mode": "subscription", "payment_status": "no_payment_required", "amount_total": 0, "currency": "dkk", "subscription": "sub_1"}
	if status := sendEvent(t, b, "evt_sub", "checkout.session.completed", completed, webhookSecret); status != 200 {
		t.Fatalf("subscription completion=%d", status)
	}
	for _, renewal := range []struct {
		period, invoice string
		created         time.Time
		amount          int64
	}{
		{monthPeriod(lastMonth), "in_with_addon", boundary.Add(-30 * time.Minute), 40000},
		{monthPeriod(boundary), "in_without_addon", boundary, 30000},
	} {
		cycle := map[string]any{"id": renewal.invoice, "billing_reason": "subscription_cycle",
			"amount_paid": renewal.amount, "currency": "dkk", "created": renewal.created.Unix(),
			"parent": map[string]any{"subscription_details": map[string]any{"subscription": "sub_1"}}}
		for range 2 {
			if status := sendEvent(t, b, "evt_"+renewal.invoice, "invoice.paid", cycle, webhookSecret); status != 200 {
				t.Fatalf("renewal for %s=%d", renewal.period, status)
			}
		}
		var amount int64
		var reference string
		err := b.pool.QueryRow(t.Context(), `SELECT gross_minor,provider_ref FROM portal_order_charges
WHERE order_id=$1 AND period=$2 AND state='settled'`, order, renewal.period).Scan(&amount, &reference)
		if err != nil || amount != renewal.amount || reference != renewal.invoice {
			t.Fatalf("renewal for %s recorded %d (%s): %v", renewal.period, amount, reference, err)
		}
	}
	if charges := chargeStates(t, b); len(charges) != 2 {
		t.Fatalf("expected one charge per month after replay, got %v", charges)
	}
}

// emailCardOrder places a card order with email sending as a monthly add-on.
func emailCardOrder(t *testing.T) (*browserFixture, *fakeStripe) {
	t.Helper()
	b, fake := cardOrderFixture(t, 600000, 30000)
	f, _ := launchOrderForm(t, b, "en", "card")
	f["addon"] = []string{"email:1:100"}
	if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/orders", f, b.site.URL); status != 303 {
		t.Fatalf("card order=%d", status)
	}
	return b, fake
}

// TestMonthlyAfterEnds names each month in which an ended add-on lowers the amount.
func TestMonthlyAfterEnds(t *testing.T) {
	month := func(m time.Month) *time.Time {
		first := time.Date(2027, m, 1, 0, 0, 0, 0, time.UTC)
		return &first
	}
	order := func(change func(*projectOrder)) projectOrder {
		o := projectOrder{Collection: "invoice", MonthlyMinor: 60000, Addons: []orderAddon{
			{ID: "statistics", Kind: "monthly", Quantity: 1, UnitMinor: 7500}, {ID: "email", Kind: "monthly", Quantity: 1, UnitMinor: 7500}}}
		change(&o)
		return o
	}
	for name, trial := range map[string]struct {
		order projectOrder
		want  []monthlyAmount
	}{
		"nothing ended":    {order(func(*projectOrder) {}), nil},
		"one ended":        {order(func(o *projectOrder) { o.Addons[1].LastMonth = month(1) }), []monthlyAmount{{"2027-02", 525}}},
		"different months": {order(func(o *projectOrder) { o.Addons[0].LastMonth, o.Addons[1].LastMonth = month(3), month(1) }), []monthlyAmount{{"2027-02", 525}, {"2027-04", 450}}},
		"the same month":   {order(func(o *projectOrder) { o.Addons[0].LastMonth, o.Addons[1].LastMonth = month(12), month(12) }), []monthlyAmount{{"2028-01", 450}}},
		"all billing ends": {order(func(o *projectOrder) { o.Addons[0].LastMonth, o.End = month(1), &orderEnd{LastMonth: *month(2)} }), nil},
		"withdrawn":        {order(func(o *projectOrder) { o.Addons[0].LastMonth, o.Withdrawn = month(1), month(1) }), nil},
	} {
		if got := trial.order.MonthlyAfterEnds(); !slices.Equal(got, trial.want) {
			t.Errorf("%s: got %v, want %v", name, got, trial.want)
		}
	}
}

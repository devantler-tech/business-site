package identity

import (
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

const clientEndPath = "/portal/requests/" + proposalRequestID + "/order-end"

func billingFixtureWithStatistics(t *testing.T) *browserFixture {
	t.Helper()
	b := billingFixture(t)
	order := orderForm(t, b, "en")
	order["addon"] = []string{"statistics:1:75"}
	if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/orders", order, b.site.URL); status != 303 {
		t.Fatalf("order = %d", status)
	}
	return b
}

func TestClientOrderCancellationRequiresConfirmation(t *testing.T) {
	b := billingFixtureWithStatistics(t)
	addonForm, _ := addonEndForm(t, b, "statistics")
	orderForm := clientEndForm(t, b, "en", currentMonth(time.Now()).Format("2006-01"))
	for _, action := range []struct {
		path string
		form url.Values
	}{
		{path: clientEndPath, form: orderForm},
		{path: "/portal/requests/" + proposalRequestID + "/addon-end", form: addonForm},
	} {
		if !billingEndFingerprint.MatchString(action.form.Get("billing_review")) || action.form.Get("confirmation") != "yes" {
			t.Fatalf("the receipt has no complete confirmation for %s", action.path)
		}
		action.form.Del("confirmation")
		if status, _, _ := b.request("POST", action.path, action.form, b.site.URL); status != 400 {
			t.Fatalf("end without acknowledgment returned %d for %s", status, action.path)
		}
	}
	var ends int
	if err := b.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_order_ends) + (SELECT count(*) FROM portal_addon_ends)`).Scan(&ends); err != nil || ends != 0 {
		t.Fatalf("unconfirmed cancellations recorded: %d (%v)", ends, err)
	}
}

func TestClientOrderCancellationRechecksBothTabs(t *testing.T) {
	b := billingFixtureWithStatistics(t)
	month := currentMonth(time.Now()).Format("2006-01")
	stale := clientEndForm(t, b, "da", month)
	_, english := addonEndForm(t, b, "statistics")
	first := mustPage(t, b, invoicePacePath+"?lang=en")
	withdrawal := strings.Index(first, "Withdraw from contract</summary>")
	review := strings.Index(first, "Review ending hosting</a>")
	if withdrawal < 0 || review <= withdrawal ||
		!strings.Contains(english, "75 DKK per month stops") || !strings.Contains(english, "remaining monthly amount is 99 DKK") ||
		!strings.Contains(english, `type="checkbox" name="confirmation" value="yes" required>`) {
		t.Fatal("the receipt does not offer withdrawal first and an unchecked cancellation review")
	}
	danish := mustPage(t, b, invoicePacePath+"?lang=da&end=statistics")
	if !strings.Contains(danish, "Det resterende månedsbeløb er 99 DKK.") || strings.Contains(danish, "The remaining monthly amount") {
		t.Fatal("the Danish add-on review does not use a Danish remaining amount")
	}
	addon := workNativeForm(t, danish, "requests/"+proposalRequestID+"/addon-end")
	if status, _, h := b.request("POST", "/portal/requests/"+proposalRequestID+"/addon-end", addon, b.site.URL); status != 303 || strings.Contains(h.Get("Location"), "changed") {
		t.Fatalf("add-on end = %d, %s", status, h.Get("Location"))
	}
	if status, _, h := b.request("POST", clientEndPath, stale, b.site.URL); status != 303 || !strings.HasSuffix(h.Get("Location"), "?lang=da&billing-end=changed#billing-end") {
		t.Fatalf("stale hosting review = %d, %s", status, h.Get("Location"))
	}
	var ends int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_order_ends`).Scan(&ends); err != nil || ends != 0 {
		t.Fatalf("stale hosting review recorded %d endings (%v)", ends, err)
	}
	updated := clientEndForm(t, b, "da", month)
	if updated.Get("billing_review") == stale.Get("billing_review") {
		t.Fatal("the changed monthly amount has the old review fingerprint")
	}
	for range 2 {
		if status, _, h := b.request("POST", clientEndPath, updated, b.site.URL); status != 303 || strings.Contains(h.Get("Location"), "changed") {
			t.Fatalf("reconfirmed hosting end = %d, %s", status, h.Get("Location"))
		}
	}
	var hostingText, addonText string
	if err := b.pool.QueryRow(t.Context(), `SELECT
 (SELECT client_confirmation FROM portal_order_ends),
 (SELECT client_confirmation FROM portal_addon_ends WHERE addon_id='statistics')`).Scan(&hostingText, &addonText); err != nil ||
		!strings.Contains(hostingText, "99 DKK om måneden") || strings.Contains(hostingText, "174 DKK") ||
		!strings.Contains(hostingText, "Ved bekræftelse") || strings.Contains(hostingText, "Confirming ends billing") ||
		!strings.Contains(addonText, "75 DKK om måneden bortfalder") || !strings.Contains(addonText, "Det resterende månedsbeløb er 99 DKK.") ||
		strings.Contains(addonText, "The remaining monthly amount") {
		t.Fatalf("the stored confirmations differ from their reviewed amounts (%v)", err)
	}
}

func TestClientOrderCancellationShortensAnOperatorEnd(t *testing.T) {
	b, _, cfg := bookedDanishOrder(t)
	now := currentMonth(time.Now())
	pending := clientEndForm(t, b, "en", now.Format("2006-01"))
	client := b.client
	operator, _ := operatorEndForm(t, b, "end-before-client-confirmation")
	if status, _, _ := b.request("POST", orderEndPath, endForm(operator, now.AddDate(0, 1, 0)), b.site.URL); status != 303 {
		t.Fatalf("operator end = %d", status)
	}
	owner := b.client
	b.client = client
	if fresh := clientEndForm(t, b, "en", monthPeriod(now)); fresh.Get("billing_review") != pending.Get("billing_review") {
		t.Fatal("the operator notice changed what the customer agreed to end")
	}
	for range 2 {
		if status, _, h := b.request("POST", clientEndPath, pending, b.site.URL); status != 303 || strings.Contains(h.Get("Location"), "changed") {
			t.Fatalf("client's confirmation = %d, %s", status, h.Get("Location"))
		}
	}
	var intact bool
	if err := b.pool.QueryRow(t.Context(), `SELECT source='operator' AND last_month=$1 AND client_confirmation IS NULL FROM portal_order_ends`, now.AddDate(0, 1, 0)).Scan(&intact); err != nil || !intact {
		t.Fatalf("the old confirmation changed the operator end (%v)", err)
	}
	var statement string
	if err := b.pool.QueryRow(t.Context(), `SELECT x.client_confirmation FROM portal_earlier_order_ends x
 JOIN portal_orders o ON o.id=x.order_id WHERE (x.client_issuer,x.client_subject)=(o.client_issuer,o.client_subject) AND x.last_month=$1`, now).Scan(&statement); err != nil {
		t.Fatal("missing earlier end or customer identity", err)
	}
	want := reviewBillingEnd(projectOrder{MonthlyMinor: 9900, MonthlyFrom: now.AddDate(0, 1, 0)}, nil, now, "en")
	if statement != want.statement() || pending.Get("billing_review") != want.Fingerprint(pending.Get("order"), "en") {
		t.Fatal("the stored wording differs from the confirmed review")
	}
	if body := mustPage(t, b, "/portal/requests/"+proposalRequestID+"?lang=da"); !strings.Contains(body, "efter "+monthPeriod(now)) || strings.Contains(body, "Opsig månedlig betaling") || strings.Contains(body, "end=hosting") {
		t.Fatal("the receipt does not show the earlier end")
	}
	b.client = owner
	if status, _, _ := b.request("POST", orderEndPath, endForm(operator, now.AddDate(0, 1, 0)), b.site.URL); status != 303 {
		t.Fatalf("repeated operator notice = %d", status)
	}
	sent := endingMails(deliverFixtureMail(t, b, &fakeMailer{}))
	if len(sent) != 2 || !strings.Contains(sent[1].Body, "You have ended hosting") || !strings.Contains(sent[1].Body, "before the first monthly payment") {
		t.Fatal("expected one notice and one earlier end confirmation")
	}
	if month := syncNextMonth(t, b, cfg); chargeStates(t, b)[month] != "" {
		t.Fatalf("charged %s after the customer ended this month", month)
	}
}

// receiptOrderForm reads the receipt in lang with the CSRF token and order
// that the client's own order forms post.
func receiptOrderForm(t *testing.T, b *browserFixture, lang string) (string, url.Values) {
	t.Helper()
	status, body, _ := b.request("GET", "/portal/requests/"+proposalRequestID+"?lang="+lang, nil, "")
	csrf := csrfInput.FindStringSubmatch(body)
	order := regexp.MustCompile(`name="order" value="([A-Z2-7]{26})"`).FindStringSubmatch(body)
	if status != 200 || len(csrf) != 2 || len(order) != 2 {
		t.Fatalf("receipt has no client order form: %d", status)
	}
	return body, url.Values{"csrf_token": {html.UnescapeString(csrf[1])}, "lang": {lang}, "order": {order[1]}}
}

// clientEndForm reads the client's own end form from the receipt, under a
// button that names the action and the last month.
func clientEndForm(t *testing.T, b *browserFixture, lang, lastMonth string) url.Values {
	t.Helper()
	body := mustPage(t, b, invoicePacePath+"?lang="+lang+"&end=hosting")
	month, err := time.Parse("2006-01", lastMonth)
	if err != nil {
		t.Fatal(err)
	}
	label := endHostingLabel(month, lang)
	if !strings.Contains(body, ">"+label+"</button>") || !strings.Contains(body, " "+lastMonth+".") {
		t.Fatal("receipt offers the client no end form")
	}
	return workNativeForm(t, body, "requests/"+proposalRequestID+"/order-end")
}

func clientEnd(t *testing.T, b *browserFixture) (source string, last time.Time, operator bool) {
	t.Helper()
	if err := b.pool.QueryRow(b.f.ctx, `SELECT source,last_month,operator_issuer IS NOT NULL OR client_subject IS NULL FROM portal_order_ends`).Scan(&source, &last, &operator); err != nil {
		t.Fatal("order end not recorded", err)
	}
	return source, last, operator
}

// TestInvoiceBillingClientEndsMonthlyBilling lets the client end an invoice
// order's monthly billing after the current month, in the portal where they
// ordered (Consumer Contracts Act, section 28 a). No monthly invoice follows.
func TestInvoiceBillingClientEndsMonthlyBilling(t *testing.T) {
	b, fake, cfg := bookedDanishOrder(t)
	f := clientEndForm(t, b, "da", currentMonth(time.Now()).Format("2006-01"))
	for name, bad := range map[string]url.Values{
		"chosen month":   func() url.Values { g := url.Values{}; copyForm(g, f); g.Set("last_month", "2030-01"); return g }(),
		"no order":       func() url.Values { g := url.Values{}; copyForm(g, f); g.Del("order"); return g }(),
		"repeated order": func() url.Values { g := url.Values{}; copyForm(g, f); g.Add("order", f.Get("order")); return g }(),
	} {
		if status, _, _ := b.request("POST", clientEndPath, bad, b.site.URL); status != 400 {
			t.Fatalf("%s admitted: %d", name, status)
		}
	}
	other := url.Values{}
	copyForm(other, f)
	other.Set("order", strings.Repeat("A", 26))
	if status, _, _ := b.request("POST", clientEndPath, other, b.site.URL); status != 409 {
		t.Fatalf("another order's end admitted: %d", status)
	}
	for range 2 {
		if status, _, h := b.request("POST", clientEndPath, f, b.site.URL); status != 303 || h.Get("Location") != "/portal/requests/"+proposalRequestID+"?lang=da" {
			t.Fatalf("end or retry refused: %d", status)
		}
	}
	now := currentMonth(time.Now())
	if source, last, operator := clientEnd(t, b); source != "client" || !last.Equal(now) || operator {
		t.Fatalf("end recorded as %s after %v", source, last)
	}
	month := syncNextMonth(t, b, cfg)
	if states := chargeStates(t, b); len(states) != 1 || fake.count() != 1 {
		t.Fatalf("billing continued after the client's last month (%s): %v", month, states)
	}
	_, body, _ := b.request("GET", "/portal/requests/"+proposalRequestID+"?lang=da", nil, "")
	if !strings.Contains(body, "Månedlig betaling slutter") || !strings.Contains(body, "efter "+now.Format("2006-01")) || strings.Contains(body, "Opsig månedlig betaling") || strings.Contains(body, "end=hosting") {
		t.Fatal("the receipt does not show the client's end")
	}
}

// TestPrivateCardClientEndsTheSubscription ends a card order's subscription
// from the client's receipt when it would next renew. An operator cannot use
// the client's form, and a closed card gate offers and admits nothing.
func TestPrivateCardClientEndsTheSubscription(t *testing.T) {
	b, fake := subscribedCardOrder(t)
	now := time.Now().UTC()
	cfg := *b.svc.cards.Load()
	cfg.Now = func() time.Time { return now }
	b.svc.cards.Store(&cfg)
	f := clientEndForm(t, b, "en", now.Format("2006-01"))
	cardFlags(t, b, false)
	if _, body, _ := b.request("GET", "/portal/requests/"+proposalRequestID+"?lang=en", nil, ""); strings.Contains(body, "End monthly billing") || strings.Contains(body, "end=hosting") {
		t.Fatal("a closed card gate offers the end form")
	}
	if status, _, _ := b.request("POST", clientEndPath, f, b.site.URL); status != 403 {
		t.Fatalf("a closed card gate admitted the end: %d", status)
	}
	cardFlags(t, b, true)
	clientSession := b.client
	g, _ := operatorEndForm(t, b, "card-end-operator")
	operatorSession := b.client
	if status, _, _ := b.request("POST", clientEndPath, g, b.site.URL); status == 303 {
		t.Fatal("an operator ended the order through the client's form")
	}
	var ends int
	if err := b.pool.QueryRow(b.f.ctx, `SELECT count(*) FROM portal_order_ends`).Scan(&ends); err != nil || ends != 0 {
		t.Fatal("a refused end was recorded", err)
	}
	b.client = clientSession
	// Stripe's first answer fails: the client's end still stands, and the
	// operator's page offers to ask Stripe again.
	fake.mu.Lock()
	fake.failCancel = true
	fake.mu.Unlock()
	if status, _, _ := b.request("POST", clientEndPath, clientEndForm(t, b, "en", now.Format("2006-01")), b.site.URL); status != 303 {
		t.Fatalf("client end refused: %d", status)
	}
	b.client = operatorSession
	if _, body, _ := b.request("GET", "/portal/operator/requests/"+proposalRequestID+"?lang=en", nil, ""); !strings.Contains(body, "Ask Stripe again") {
		t.Fatal("an unconfirmed client end is not offered again to the operator")
	}
	if status, _, _ := b.request("POST", orderEndPath, endForm(g, now), b.site.URL); status != 303 {
		t.Fatalf("asking Stripe again refused: %d", status)
	}
	b.client = clientSession
	fake.mu.Lock()
	cancels := append([]url.Values(nil), fake.cancels...)
	fake.mu.Unlock()
	renewal := time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, time.UTC)
	if len(cancels) != 2 || cancels[1].Get("subscription") != "sub_1" || cancels[1].Get("cancel_at") != strconv.FormatInt(renewal.Unix(), 10) || cancels[1].Get("proration_behavior") != "none" {
		t.Fatalf("subscription end request differs: %v", cancels)
	}
	if source, _, operator := clientEnd(t, b); source != "client" || operator {
		t.Fatalf("end recorded as %s", source)
	}
	if _, body, _ := b.request("GET", "/portal/requests/"+proposalRequestID+"?lang=en", nil, ""); !strings.Contains(body, "Monthly billing ends") || strings.Contains(body, "End monthly billing") || strings.Contains(body, "end=hosting") {
		t.Fatal("the receipt does not show the client's end")
	}
}

// copyForm copies a form so a case can change it without touching the original.
func copyForm(dst, src url.Values) {
	for k, v := range src {
		dst[k] = append([]string(nil), v...)
	}
}

func TestCardCancellationUsesTheSameCutoffForHostingAndAddOns(t *testing.T) {
	now := time.Now().UTC()
	cutoff := time.Date(now.Year(), now.Month()+2, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name      string
		now       time.Time
		lastMonth time.Time
	}{
		{"before UTC renewal", cutoff.Add(-30 * time.Minute), cutoff.AddDate(0, -1, 0)},
		{"after UTC renewal", cutoff.Add(30 * time.Minute), cutoff},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, fake := emailCardOrder(t)
			if sendEvent(t, b, "evt_sub", "checkout.session.completed", map[string]any{
				"id": "cs_test_2", "mode": "subscription", "payment_status": "no_payment_required",
				"amount_total": 0, "currency": "dkk", "subscription": "sub_1",
			}, webhookSecret) != 200 {
				t.Fatal("subscription completion refused")
			}
			cfg := *b.svc.cards.Load()
			cfg.Now = func() time.Time { return tc.now }
			b.svc.cards.Store(&cfg)
			fake.mu.Lock()
			fake.items = map[string][]string{"sub_1": {"email"}}
			fake.mu.Unlock()

			month := tc.lastMonth.Format("2006-01")
			for _, lang := range []string{"en", "da"} {
				body := mustPage(t, b, invoicePacePath+"?lang="+lang+"&end=hosting")
				addonPage := mustPage(t, b, invoicePacePath+"?lang="+lang+"&end=email")
				hosting, addon := "Hosting and monthly add-ons run through "+month+".", ">End this add-on after "+month+"</button>"
				if lang == "da" {
					hosting, addon = "Hosting og månedlige tilvalg fortsætter til og med "+month+".", ">Opsig tilvalget efter "+month+"</button>"
				}
				if !strings.Contains(body, hosting) || !strings.Contains(addonPage, addon) {
					t.Errorf("%s receipt does not give hosting and its add-on the same last month %s", lang, month)
				}
			}

			addon, _ := addonEndForm(t, b, "email")
			if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/addon-end", addon, b.site.URL); status != 303 {
				t.Fatalf("add-on end refused: %d", status)
			}
			hosting := clientEndForm(t, b, "en", month)
			if status, _, _ := b.request("POST", clientEndPath, hosting, b.site.URL); status != 303 {
				t.Fatalf("hosting end refused: %d", status)
			}
			if source, last, operator := clientEnd(t, b); source != "client" || !last.Equal(tc.lastMonth) || operator {
				t.Errorf("hosting last billed month is %s, want %s", last.Format("2006-01"), month)
			}
			var addonLast time.Time
			if err := b.pool.QueryRow(t.Context(), `SELECT last_month FROM portal_addon_ends WHERE addon_id='email'`).Scan(&addonLast); err != nil {
				t.Fatal(err)
			}
			if !addonLast.Equal(tc.lastMonth) {
				t.Errorf("add-on last billed month is %s, want %s", addonLast.Format("2006-01"), month)
			}
			fake.mu.Lock()
			cancels := append([]url.Values(nil), fake.cancels...)
			fake.mu.Unlock()
			wantCancelAt := strconv.FormatInt(tc.lastMonth.AddDate(0, 1, 0).Unix(), 10)
			if len(cancels) != 1 || cancels[0].Get("cancel_at") != wantCancelAt || cancels[0].Get("proration_behavior") != "none" {
				t.Errorf("subscription end does not match the next renewal: %v", cancels)
			}
		})
	}
}

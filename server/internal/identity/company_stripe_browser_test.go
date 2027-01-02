package identity

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/stripe"
	"github.com/devantler-tech/business-site/server/internal/stripe/fixture"
)

type stripeFixtureTransport func(*http.Request) (*http.Response, error)

func (transport stripeFixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return transport(r)
}

func TestCompanyOrderCompletesThroughSandboxWithoutLiveBilling(t *testing.T) {
	b := newCompanyOperatorFixture(t)
	grantCompanyWorkspaceFixture(t)
	b.svc.RequireCompanyStripeCheckout()
	flags := func(enabled bool) {
		setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-internal-ordering", "portal-invoice-billing", "portal-company-stripe-test"),
			[]any{true, true, true, true, true, true, true, true, enabled})
	}
	flags(true)
	now := time.Now().UTC()
	const sessionID = "cs_test_company_fixture"
	const testURL = "https://checkout.stripe.com/c/pay/" + sessionID
	const signingSecret = "whsec_internal_fixture"
	var createdSessions atomic.Int32
	stripeClient, err := stripe.NewSandbox("rk_test_fixture", stripeFixtureTransport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer rk_test_fixture" {
			t.Error("company order used another Stripe key")
		}
		var payload string
		switch r.URL.Path {
		case "/v1/tax_rates/txr_fixture":
			payload = `{"id":"txr_fixture","active":true,"inclusive":true,"percentage":25,"livemode":false}`
		case "/v1/checkout/sessions":
			createdSessions.Add(1)
			if err := r.ParseForm(); err != nil {
				t.Error(err)
			}
			order := r.PostForm.Get("client_reference_id")
			if order == "" || r.PostForm.Get("line_items[0][price_data][unit_amount]") != "299500" ||
				r.PostForm.Get("metadata[portal_company_order]") != order || r.PostForm.Has("customer_email") {
				t.Error("checkout did not carry the correct company test order, amount and data minimization")
			}
			response, err := json.Marshal(map[string]any{
				"id": sessionID, "url": testURL, "livemode": false, "mode": "payment",
				"client_reference_id": order, "expires_at": now.Add(time.Hour).Unix(),
			})
			if err != nil {
				t.Error(err)
			}
			payload = string(response)
		default:
			return nil, errors.New("unexpected Stripe request")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(payload))}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	if err = b.svc.EnableCompanyStripeCheckout(CompanyStripeCheckout{
		Client: stripeClient, SigningSecret: signingSecret, TaxRate: "txr_fixture", Now: func() time.Time { return now },
	}); err != nil {
		t.Fatal(err)
	}
	requestID := secret()
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
 VALUES($1,'devantler-tech',$2,'website','Company sandbox fixture','Build a contact page')`, requestID, secret()); err != nil {
		t.Fatal(err)
	}
	receipt := "/portal/requests/" + requestID
	checkout, action := openCompanyOfferCheckout(t, b, receipt, "2995", "0")
	form := workNativeForm(t, checkout, "orders")
	form.Set("collection", "internal")
	flags(false)
	status, _, _ := b.request(http.MethodPost, receipt+"/orders", form, b.site.URL)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("the order bypassed a paused sandbox: %d", status)
	}
	flags(true)
	action(receipt+"/orders", form)
	if !strings.Contains(mustPage(t, b, receipt+"?lang=en"), testURL) {
		t.Fatal("the customer receipt did not link to the test Checkout")
	}
	var order string
	var testCheckout bool
	if err := b.pool.QueryRow(t.Context(), `SELECT id,company_test_checkout FROM portal_orders WHERE request_id=$1`,
		requestID).Scan(&order, &testCheckout); err != nil || !testCheckout {
		t.Fatalf("the order did not require a simulated payment: %v", err)
	}
	var confirmation string
	if err := b.pool.QueryRow(t.Context(), `SELECT body FROM portal_mail_outbox WHERE order_id=$1 AND kind='order-confirmation'`, order).Scan(&confirmation); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(confirmation, "Payment: Stripe Test mode. No money is charged.") ||
		strings.Contains(confirmation, "Payment: 0 DKK to pay") || strings.Contains(confirmation, testURL) {
		t.Fatal("the company confirmation must direct the buyer to the portal to make a simulated payment")
	}
	tx, err := b.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	missingAttempt := companyCheckoutIntent{Purpose: "one-time", Attempt: 2, Expected: 299500}
	unmatchedSession := stripe.Session{
		ID: "cs_test_unmatched_fixture", URL: "https://checkout.stripe.com/c/pay/cs_test_unmatched_fixture",
		ExpiresAt: now.Add(time.Hour).Unix(),
	}
	err = recordCompanyCheckoutSession(t.Context(), tx, order, missingAttempt, unmatchedSession, false)
	rollbackProposalWrite(t.Context(), tx)
	if !errors.Is(err, errTriageStorage) {
		t.Fatalf("checkout without a prepared attempt must be refused: %v", err)
	}
	checkFunding := func(want bool) {
		t.Helper()
		ctx := t.Context()
		tx, err := b.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer rollbackProposalWrite(ctx, tx)
		funding, err := readInitialWorkFunding(ctx, tx, fundingOrder{workOrder: workOrder{ID: order, Collection: "internal"}}, operatorWorkspace)
		if want && (err != nil || funding.InternalWorkspace != operatorWorkspace) || !want && !errors.Is(err, errProposalConflict) {
			t.Fatalf("simulated funding ready=%t did not match checkout state: %v", want, err)
		}
	}
	checkFunding(false)
	now = now.Add(61 * time.Minute)
	if err := b.svc.ensureCompanyStripeCheckouts(t.Context(), order, b.site.URL+"/portal", "en"); err != nil || createdSessions.Load() != 1 {
		t.Fatalf("local expiry replaced a test Checkout before Stripe confirmed its outcome: sessions=%d err=%v", createdSessions.Load(), err)
	}
	session := map[string]any{
		"id": sessionID, "livemode": false, "mode": "payment", "payment_status": "paid",
		"amount_total": 299500, "currency": "dkk", "client_reference_id": order,
	}
	response, err := json.Marshal(map[string]any{
		"id": "evt_fixture", "type": "checkout.session.completed", "api_version": "2026-11-18.endive",
		"livemode": false, "data": map[string]any{"object": session},
	})
	if err != nil {
		t.Fatal(err)
	}
	wrongAmount := strings.Replace(string(response), `"amount_total":299500`, `"amount_total":299501`, 1)
	if status := postCompanyStripeEvent(t, b, "/portal/stripe/company-test-webhook", wrongAmount, signingSecret, now); status != http.StatusInternalServerError {
		t.Fatalf("payment with a different amount from its checkout attempt was not refused: %d", status)
	}
	checkFunding(false)
	for range 2 {
		status := postCompanyStripeEvent(t, b, "/portal/stripe/company-test-webhook", string(response), signingSecret, now)
		if status != http.StatusOK {
			t.Fatalf("signed test payment was not recorded: %d", status)
		}
	}
	checkFunding(true)
	for _, localized := range []struct{ lang, paid, legacy string }{
		{"en", "Test payment complete", "0 DKK to pay"},
		{"da", "Testbetaling gennemført", "0 DKK at betale"},
	} {
		page := mustPage(t, b, receipt+"?lang="+localized.lang)
		if !strings.Contains(page, localized.paid) || strings.Contains(page, localized.legacy) {
			t.Errorf("%s receipt must show the test payment without the legacy zero-price wording", localized.lang)
		}
	}
	var effects int
	if err := b.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_order_charges) +
 (SELECT count(*) FROM portal_invoices) + (SELECT count(*) FROM portal_card_checkouts) +
 (SELECT count(*) FROM portal_stripe_events) + (SELECT count(*) FROM portal_launch_places)`).Scan(&effects); err != nil || effects != 0 {
		t.Fatalf("the company order had live billing effects: %d, %v", effects, err)
	}
}

func TestCompanyStripeWebhookAcceptsOnlyTheSandboxEndpointAndEvent(t *testing.T) {
	b := newBrowserFixture(t)
	b.atRoot()
	const signingSecret = "whsec_internal_fixture"
	now := time.Now().UTC()
	client, err := stripe.NewSandbox("rk_test_fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = b.svc.EnableCompanyStripeCheckout(CompanyStripeCheckout{
		Client: client, SigningSecret: signingSecret, TaxRate: "txr_fixture", Now: func() time.Time { return now },
	}); err != nil {
		t.Fatal(err)
	}
	const event = `{"id":"evt_fixture","type":"checkout.session.completed","livemode":false,"data":{"object":{
 "id":"cs_test_fixture","livemode":false,"mode":"payment","payment_status":"paid","amount_total":299500,"currency":"dkk","client_reference_id":"company-order"}}}`
	post := func(path, body, secret string) int { return postCompanyStripeEvent(t, b, path, body, secret, now) }
	const path = "/stripe/company-test-webhook"
	if got := post(path, event, signingSecret); got != http.StatusNotFound {
		t.Fatalf("the company webhook answered before activation: %d", got)
	}
	setFixturePortalFlags(t, b, []string{
		"portal-identity", "portal-requests", "portal-proposals", "portal-proposal-sharing",
		"portal-proposal-acceptance", "portal-internal-ordering", "portal-company-stripe-test",
	}, []any{true, true, true, true, true, true, true})
	if got := post("/portal"+path, event, signingSecret); got != http.StatusMethodNotAllowed {
		t.Fatalf("the legacy prefixed path accepted the webhook: %d", got)
	}
	if got := post(path, event, "whsec_other_fixture"); got != http.StatusBadRequest {
		t.Fatalf("the company webhook accepted another signature: %d", got)
	}
	live := strings.Replace(event, `"livemode":false`, `"livemode":true`, 1)
	if got := post(path, live, signingSecret); got != http.StatusBadRequest {
		t.Fatalf("the company webhook accepted an explicitly live event: %d", got)
	}
	if got := post(path, event, signingSecret); got != http.StatusOK {
		t.Fatalf("the company webhook could not acknowledge an unrelated test Checkout: %d", got)
	}
	var liveEvents, companyCheckouts int
	if err := b.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_stripe_events),
 (SELECT count(*) FROM portal_company_stripe_checkouts)`).Scan(&liveEvents, &companyCheckouts); err != nil || liveEvents != 0 || companyCheckouts != 0 {
		t.Fatalf("a sandbox event created billing effects for an unknown order: %d live, %d test, %v", liveEvents, companyCheckouts, err)
	}
}

const companyMonthlySigningSecret = "whsec_internal_fixture"

func newCompanyMonthlyCheckoutFixture(t *testing.T) *browserFixture {
	t.Helper()
	b := newCompanyOperatorFixture(t)
	grantCompanyWorkspaceFixture(t)
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-internal-ordering", "portal-invoice-billing", "portal-company-stripe-test"),
		[]any{true, true, true, true, true, true, true, true, true})
	return b
}

func enableCompanyMonthlyCheckoutFixture(t *testing.T, b *browserFixture, now func() time.Time, transport stripeFixtureTransport) {
	t.Helper()
	client, err := stripe.NewSandbox("rk_test_fixture", transport)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.svc.EnableCompanyStripeCheckout(CompanyStripeCheckout{
		Client: client, SigningSecret: companyMonthlySigningSecret, TaxRate: "txr_fixture", Now: now,
	}); err != nil {
		t.Fatal(err)
	}
}

func placeCompanyFixtureOrder(t *testing.T, b *browserFixture, title, oneTime, monthly, addon string) (string, func(string, url.Values)) {
	t.Helper()
	request := secret()
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
 VALUES($1,'devantler-tech',$2,'website',$3,'Host a contact page')`, request, secret(), title); err != nil {
		t.Fatal(err)
	}
	receipt := "/portal/requests/" + request
	checkout, action := openCompanyOfferCheckout(t, b, receipt, oneTime, monthly)
	form := workNativeForm(t, checkout, "orders")
	form.Set("collection", "internal")
	if addon != "" {
		form.Set("addon", addon)
	}
	action(receipt+"/orders", form)
	return request, action
}

func TestCompanyCheckoutReusesAttemptAfterLostResponse(t *testing.T) {
	b := newCompanyMonthlyCheckoutFixture(t)
	now := time.Now().UTC()
	var firstKey, firstForm string
	var oneTime, monthly int
	enableCompanyMonthlyCheckoutFixture(t, b, func() time.Time { return now }, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/v1/tax_rates/txr_fixture" {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"id":"txr_fixture","active":true,"inclusive":true,"percentage":25,"livemode":false}`))}, nil
		}
		if r.URL.Path != "/v1/checkout/sessions" || r.ParseForm() != nil {
			return nil, errors.New("unexpected test checkout request")
		}
		mode := r.PostForm.Get("mode")
		if mode == "subscription" {
			monthly++
			key, form := r.Header.Get("Idempotency-Key"), r.PostForm.Encode()
			if monthly == 1 {
				firstKey, firstForm = key, form
				return nil, errors.New("test provider completed the request but the response was lost")
			}
			if firstKey == "" || firstKey != key || firstForm != form {
				t.Error("the retry changed the provider's idempotency key or request")
			}
		} else {
			oneTime++
		}
		id := "cs_test_recovery_" + mode
		payload, err := json.Marshal(map[string]any{"id": id, "url": "https://checkout.stripe.com/c/pay/" + id,
			"mode": mode, "livemode": false, "status": "open", "client_reference_id": r.PostForm.Get("client_reference_id"),
			"expires_at": now.Add(time.Hour).Unix()})
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(payload)))}, nil
	})
	request, _ := placeCompanyFixtureOrder(t, b, "Checkout retry fixture", "2995", "125", "")
	var order string
	var persisted int
	if err := b.pool.QueryRow(t.Context(), `SELECT id,(SELECT count(*) FROM portal_company_stripe_checkouts WHERE order_id=o.id)
 FROM portal_orders o WHERE request_id=$1`, request).Scan(&order, &persisted); err != nil || persisted != 1 {
		t.Fatalf("losing the monthly response lost a previously recorded payment session: %d, %v", persisted, err)
	}
	if err := b.svc.ensureCompanyStripeCheckouts(t.Context(), order, b.site.URL+"/portal", "da"); err != nil {
		t.Fatal(err)
	}
	if oneTime != 1 || monthly != 2 {
		t.Fatalf("unexpected provider calls after retry: one-time=%d, monthly=%d", oneTime, monthly)
	}
}

func TestCompanyCheckoutUsesSignedEventAfterReplayWindow(t *testing.T) {
	b := newCompanyMonthlyCheckoutFixture(t)
	now := time.Now().UTC()
	var key string
	var sends int
	enableCompanyMonthlyCheckoutFixture(t, b, func() time.Time { return now }, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/v1/tax_rates/txr_fixture":
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"id":"txr_fixture","active":true,"inclusive":true,"percentage":25,"livemode":false}`))}, nil
		case "/v1/checkout/sessions":
			sends++
			if err := r.ParseForm(); err != nil {
				return nil, err
			}
			key = r.PostForm.Get("metadata[" + companyCheckoutAttemptMetadata + "]")
			return nil, errors.New("test provider response was lost")
		default:
			return nil, errors.New("unexpected provider route")
		}
	})
	request, _ := placeCompanyFixtureOrder(t, b, "Delayed event fixture", "2995", "0", "")
	var order string
	if err := b.pool.QueryRow(t.Context(), `SELECT id FROM portal_orders WHERE request_id=$1`, request).Scan(&order); err != nil {
		t.Fatal(err)
	}
	if key == "" {
		t.Fatal("the lost provider request omitted the session's reconciliation key")
	}
	if _, err := migrationDB(t).Exec(t.Context(), `UPDATE portal_company_stripe_checkout_intents SET prepared_at=clock_timestamp()-interval '25 hours'
 WHERE order_id=$1`, order); err != nil {
		t.Fatal(err)
	}
	if err := b.svc.ensureCompanyStripeCheckouts(t.Context(), order, b.site.URL+"/portal", "da"); err == nil || sends != 1 {
		t.Fatalf("an uncertain Checkout was sent again outside Stripe's retry window: sends=%d err=%v", sends, err)
	}
	event, err := json.Marshal(map[string]any{
		"id": "evt_delayed_fixture", "type": "checkout.session.completed", "livemode": false,
		"data": map[string]any{"object": map[string]any{
			"id": "cs_test_delayed_fixture", "livemode": false, "mode": "payment", "payment_status": "paid",
			"amount_total": 299500, "currency": "dkk", "client_reference_id": order,
			"expires_at": now.Add(-time.Hour).Unix(), "metadata": map[string]string{companyCheckoutAttemptMetadata: key},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	status := postCompanyStripeEvent(t, b, companyStripeWebhookPath, string(event), companyMonthlySigningSecret, now)
	var state string
	if err := b.pool.QueryRow(t.Context(), `SELECT state FROM portal_company_stripe_checkouts WHERE order_id=$1`, order).Scan(&state); err != nil || status != http.StatusOK || state != "paid" {
		t.Fatalf("the signed event did not recover the original test payment: status=%d state=%q err=%v", status, state, err)
	}
}

func TestCompanyMonthlyCheckoutRecordsOnlyPaidSandboxCycles(t *testing.T) {
	b := newCompanyMonthlyCheckoutFixture(t)
	now := time.Now().UTC()
	const sessionID = "cs_test_company_monthly"
	const subscriptionID = "sub_company_monthly"
	const total int64 = 62500
	var cancelledAt time.Time
	var duringNotice func()
	enableCompanyMonthlyCheckoutFixture(t, b, func() time.Time { return now }, func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer rk_test_fixture" {
			t.Error("company subscription used another Stripe key")
		}
		payload := `{"id":"txr_fixture","active":true,"inclusive":true,"percentage":25,"livemode":false}`
		switch r.URL.Path {
		case "/v1/checkout/sessions":
			if err := r.ParseForm(); err != nil {
				t.Error(err)
			}
			order := r.PostForm.Get("client_reference_id")
			if order == "" || r.PostForm.Get("mode") != "subscription" ||
				r.PostForm.Get("subscription_data[metadata][portal_company_order]") != order ||
				r.PostForm.Get("line_items[0][price_data][recurring][interval]") != "month" ||
				r.PostForm.Get("line_items[1][price_data][product_data][metadata][portal_addon]") != "pace-slow" {
				t.Error("expected a recurring test Checkout for this company order")
			}
			response, err := json.Marshal(map[string]any{
				"id": sessionID, "url": "https://checkout.stripe.com/c/pay/" + sessionID, "livemode": false,
				"mode": "subscription", "client_reference_id": order, "expires_at": now.Add(time.Hour).Unix(),
			})
			if err != nil {
				t.Error(err)
			}
			payload = string(response)
		case "/v1/subscriptions/" + subscriptionID:
			if r.Method != http.MethodPost || r.ParseForm() != nil || r.PostForm.Get("proration_behavior") != "none" {
				t.Error("company cancellation was not scheduled without proration")
			}
			at, err := strconv.ParseInt(r.PostForm.Get("cancel_at"), 10, 64)
			if err != nil {
				t.Error(err)
			}
			if duringNotice != nil {
				duringNotice()
				duringNotice = nil
			}
			cancelledAt = time.Unix(at, 0)
			response, err := json.Marshal(map[string]any{"id": subscriptionID, "livemode": false, "cancel_at": at})
			if err != nil {
				t.Error(err)
			}
			payload = string(response)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(payload))}, nil
	})
	request, action := placeCompanyFixtureOrder(t, b, "Monthly sandbox fixture", "0", "125", "pace-slow:1:500")
	receipt := "/portal/requests/" + request
	var order string
	var firstMonth time.Time
	if err := b.pool.QueryRow(t.Context(), `SELECT id,monthly_from FROM portal_orders WHERE request_id=$1`, request).Scan(&order, &firstMonth); err != nil {
		t.Fatal(err)
	}
	feature := secret()
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief,project_order_id)
 VALUES($1,'devantler-tech',$2,'website','Fictional feature','Revise the contact page',$3)`, feature, secret(), order); err != nil {
		t.Fatal(err)
	}
	post := func(kind string, obj map[string]any, want int) {
		t.Helper()
		obj["livemode"] = false
		body, err := json.Marshal(map[string]any{
			"id": "evt_fixture", "type": kind, "api_version": "2026-11-18.endive",
			"livemode": false, "data": map[string]any{"object": obj},
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := postCompanyStripeEvent(t, b, companyStripeWebhookPath, string(body), companyMonthlySigningSecret, now); got != want {
			t.Fatalf("%s returned %d, want %d", kind, got, want)
		}
	}
	bill := func(id, reason string, month time.Time, amount int64, want int) {
		t.Helper()
		post("invoice.paid", map[string]any{
			"id": id, "status": "paid", "billing_reason": reason, "amount_paid": amount, "currency": "dkk", "created": month.Unix(),
			"parent": map[string]any{"subscription_details": map[string]any{
				"subscription": subscriptionID, "metadata": map[string]any{"portal_company_order": order},
			}},
		}, want)
	}
	now = firstMonth.Add(time.Hour)
	bill("in_fixture_first", "subscription_cycle", firstMonth, total, http.StatusInternalServerError)
	post("checkout.session.completed", map[string]any{
		"id": sessionID, "mode": "subscription", "currency": "dkk", "client_reference_id": order,
		"subscription": subscriptionID, "payment_status": "no_payment_required",
	}, http.StatusOK)
	bill("in_fixture_manual", "manual", firstMonth, total, http.StatusOK)
	bill("in_fixture_wrong_amount", "subscription_cycle", firstMonth, 13000, http.StatusOK)
	checkCycles := func(want int) {
		t.Helper()
		var count int
		err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_company_stripe_invoices WHERE session_id=$1`, sessionID).Scan(&count)
		if err != nil || count != want {
			t.Fatalf("paid cycles=%d, want %d: %v", count, want, err)
		}
	}
	checkCycles(0)
	assertPaceFunding(t, b, feature, operatorWorkspace, now, "", "")
	beforePaidCycle := fixtureQueueRevision(t.Context(), t, b.pool)
	bill("in_fixture_first", "subscription_cycle", firstMonth, total, http.StatusOK)
	paidCycle := fixtureQueueRevision(t.Context(), t, b.pool)
	if paidCycle <= beforePaidCycle {
		t.Fatal("a paid company billing cycle must advance the work queue revision")
	}

	bill("in_fixture_first", "subscription_cycle", firstMonth, total, http.StatusOK)
	if fixtureQueueRevision(t.Context(), t, b.pool) != paidCycle {
		t.Fatal("replaying the paid invoice must preserve the work queue revision")
	}

	checkCycles(1)
	assertPaceFunding(t, b, feature, operatorWorkspace, now, "slow", monthPeriod(firstMonth))
	upgradePaceReviewFromCompanyCheckout(t, b)
	bill("in_fixture_first", "subscription_cycle", firstMonth, total, http.StatusOK)
	checkCycles(1)
	assertPaceFunding(t, b, feature, operatorWorkspace, now, "slow", monthPeriod(firstMonth))
	if fixtureQueueRevision(t.Context(), t, b.pool) != paidCycle {
		t.Fatal("upgrading Pace review and replaying the recorded invoice must preserve the work queue revision")
	}
	lateMonth := firstMonth.AddDate(0, 1, 0)
	next := lateMonth.AddDate(0, 1, 0)
	now = next.Add(-30 * time.Minute)
	page := mustPage(t, b, receipt+"?lang=en&end=hosting")
	addonReview := mustPage(t, b, receipt+"?lang=en&end=pace-slow")
	originalLastMonth := monthPeriod(lateMonth)
	if !strings.Contains(page, "Hosting and monthly add-ons run through "+originalLastMonth) ||
		!strings.Contains(addonReview, "End this add-on after "+originalLastMonth) {
		t.Fatal("the company cancellation review did not use Stripe's UTC renewal month")
	}
	now = next.Add(time.Hour)
	assertPaceFunding(t, b, feature, operatorWorkspace, now, "", "")
	accepted := lateMonth.Add(24 * time.Hour)
	const changedTotal int64 = 162500
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_pace_agreements
 (id,order_id,addon_id,addon_minor,monthly_minor,effective_month,accepted_at,issuer,subject,lang,
  review_sha256,terms_sha256,recipient,mail_subject,mail_body,notice_required,early_start_at)
 VALUES($1,$2,'pace-medium',150000,$3,$4,$5,'fixture','operator','en',$6,$6,'fixture@example.com',
  'Pace changed','Fixture agreement',true,$5)`, secret(), order, changedTotal, next, accepted, strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	// An invoice from before the change still has its original total when delivered late.
	bill("in_fixture_late", "subscription_cycle", lateMonth, total, http.StatusOK)
	checkCycles(2)
	// The unchanged subscription amount must fail to settle the new month's cycle.
	bill("in_fixture_second_stale", "subscription_cycle", next, total, http.StatusOK)
	checkCycles(2)
	bill("in_fixture_second", "subscription_cycle", next, changedTotal, http.StatusOK)
	checkCycles(3)
	changedCycle := fixtureQueueRevision(t.Context(), t, b.pool)
	bill("in_fixture_second", "subscription_cycle", next, changedTotal, http.StatusOK)
	checkCycles(3)
	if fixtureQueueRevision(t.Context(), t, b.pool) != changedCycle {
		t.Fatal("replaying the changed test invoice must preserve the work queue revision")
	}
	assertPaceFunding(t, b, feature, operatorWorkspace, now, "medium", monthPeriod(next))
	now = next.AddDate(0, 1, 0).Add(-30 * time.Minute)
	page = mustPage(t, b, receipt+"?lang=en&end=hosting")
	lastMonth := monthPeriod(next)
	if !strings.Contains(page, "Hosting and monthly add-ons run through "+lastMonth) {
		t.Fatal("the company cancellation review after the Pace change did not use Stripe's UTC renewal month")
	}
	action("/portal/company/leave?lang=en", url.Values{"csrf_token": {b.csrf(receipt)}})
	detail := "/portal/operator/requests/" + request
	end := workNativeForm(t, mustPage(t, b, detail+"?lang=en&end=hosting&last_month="+monthPeriod(next.AddDate(0, 1, 0))), "order-end")
	// The customer ends earlier while Stripe is accepting the operator's notice.
	end.Set("last_month", monthPeriod(next.AddDate(0, 1, 0)))
	duringNotice = func() {
		fixtureExec(t, migrationDB(t), `INSERT INTO portal_earlier_order_ends
 (order_id,original_last_month,last_month,client_issuer,client_subject,client_confirmation)
 SELECT id,$2,$3,client_issuer,client_subject,'End monthly services' FROM portal_orders WHERE id=$1`, order, next.AddDate(0, 1, 0), next)
	}
	action(detail+"/order-end", end)
	after := next.AddDate(0, 1, 0)
	if !cancelledAt.Equal(after) {
		t.Fatal("the test subscription did not end at the last month's renewal")
	}
	var confirmed time.Time
	var mayRewrite bool
	if err := b.pool.QueryRow(t.Context(), `SELECT has_column_privilege(current_user,
 'portal_company_stripe_checkouts','cancel_at','UPDATE')`).Scan(&mayRewrite); err != nil || mayRewrite {
		t.Fatalf("the old runtime refuses extra checkout grants: %v", err)
	}
	if err := b.pool.QueryRow(t.Context(), "SELECT cancel_at FROM portal_company_stripe_checkouts WHERE subscription_id=$1", subscriptionID).Scan(&confirmed); err != nil || !confirmed.Equal(after) {
		t.Fatalf("missing the last confirmed renewal: %v, %v", confirmed, err)
	}
	assertPaceFunding(t, b, feature, operatorWorkspace, now, "medium", lastMonth)
	assertProjectRenewal(t, b, operatorWorkspace, order, after)
	now = after.Add(time.Hour)
	bill("in_fixture_after_end", "subscription_cycle", after, changedTotal, http.StatusOK)
	checkCycles(3)
	assertPaceFunding(t, b, feature, operatorWorkspace, now, "", "")
	var live int
	if err := b.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_order_charges) + (SELECT count(*) FROM portal_invoices)`).Scan(&live); err != nil || live != 0 {
		t.Fatalf("sandbox renewals reached live accounting: %d, %v", live, err)
	}
}

func TestCompanyOperatorRetriesPendingAddonRemovalInSandbox(t *testing.T) {
	t.Run("with notice", func(t *testing.T) { companyAddonRemovalRetry(t, true) })
	t.Run("without notice", func(t *testing.T) { companyAddonRemovalRetry(t, false) })
}

func companyAddonRemovalRetry(t *testing.T, notice bool) {
	t.Helper()
	b := newCompanyMonthlyCheckoutFixture(t)
	now := time.Now().UTC()
	const session = "cs_test_company_addon_retry"
	const subscription = "sub_company_addon_retry"
	const item = "si_company_pace"
	var removals atomic.Int32
	enableCompanyMonthlyCheckoutFixture(t, b, func() time.Time { return now }, func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer rk_test_fixture" {
			t.Error("the company add-on used another Stripe key")
		}
		var payload string
		switch r.URL.Path {
		case "/v1/tax_rates/txr_fixture":
			payload = `{"id":"txr_fixture","active":true,"inclusive":true,"percentage":25,"livemode":false}`
		case "/v1/checkout/sessions":
			if err := r.ParseForm(); err != nil {
				return nil, err
			}
			data, err := json.Marshal(map[string]any{
				"id": session, "url": "https://checkout.stripe.com/c/pay/" + session,
				"mode": "subscription", "livemode": false, "client_reference_id": r.PostForm.Get("client_reference_id"),
				"expires_at": now.Add(time.Hour).Unix(),
			})
			if err != nil {
				return nil, err
			}
			payload = string(data)
		case "/v1/subscriptions/" + subscription:
			payload = `{"id":"` + subscription + `","livemode":false,"items":{"data":[{"id":"` + item + `","price":{"product":{"metadata":{"portal_addon":"pace-slow"}}}}]}}`
		case "/v1/subscription_items/" + item:
			if r.Method != http.MethodDelete {
				t.Error("expected removal of only the named add-on")
			}
			if removals.Add(1) == 1 {
				return nil, errors.New("Stripe Test mode did not confirm the first removal")
			}
			payload = `{"id":"` + item + `","deleted":true}`
		default:
			return nil, errors.New("unexpected test Stripe route")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(payload))}, nil
	})
	request, action := placeCompanyFixtureOrder(t, b, "Company add-on retry", "0", "125", "pace-slow:1:500")
	receipt := "/portal/requests/" + request
	end := workNativeForm(t, mustPage(t, b, receipt+"?lang=en&end=pace-slow"), "addon-end")
	end.Set("confirmation", "yes")
	event := `{"id":"evt_company_addon_retry","type":"checkout.session.completed","livemode":false,"data":{"object":{
"id":"` + session + `","mode":"subscription","livemode":false,"currency":"dkk","client_reference_id":"` + end.Get("order") + `",
"subscription":"` + subscription + `","payment_status":"no_payment_required"}}}`
	if status := postCompanyStripeEvent(t, b, companyStripeWebhookPath, event, companyMonthlySigningSecret, now); status != http.StatusOK {
		t.Fatalf("the signed subscription completion returned %d", status)
	}
	if status, _, _ := b.request(http.MethodPost, receipt+"/addon-end", end, b.site.URL); status != http.StatusServiceUnavailable || removals.Load() != 1 {
		t.Fatalf("expected one unconfirmed removal, got HTTP %d and %d attempts", status, removals.Load())
	}
	if notice {
		fixtureExec(t, migrationDB(t), `INSERT INTO portal_order_ends(order_id,last_month,source,operator_issuer,operator_subject)
 SELECT id,$1,'operator','https://fixture.invalid','notice-operator' FROM portal_orders WHERE request_id=$2`,
			billingMonth("card", now).AddDate(0, 1, 0), request)
	}
	action("/portal/company/leave?lang=en", url.Values{"csrf_token": {b.csrf(receipt)}})
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-internal-ordering", "portal-invoice-billing", "portal-company-stripe-test"),
		[]any{true, true, true, true, true, true, true, false, true})
	detail := "/portal/operator/requests/" + request
	retry := workNativeForm(t, mustPage(t, b, detail+"?lang=en"), "addon-removals")
	action(detail+"/addon-removals", retry)
	action(detail+"/addon-removals", retry)
	page := mustPage(t, b, detail+"?lang=en")
	if removals.Load() != 2 || strings.Contains(page, "Ask Stripe again") {
		t.Fatalf("expected a confirmed sandbox retry, got %d attempts", removals.Load())
	}
}

func TestCompanyEndExpiresCheckoutCreatedConcurrently(t *testing.T) {
	b := newCompanyMonthlyCheckoutFixture(t)
	now := time.Now().UTC()
	const sessionID = "cs_test_company_end_race"
	const sessionPath = "/v1/checkout/sessions/" + sessionID
	var retries, expired atomic.Bool
	creating := make(chan string, 1)
	release := make(chan struct{})
	var order string
	enableCompanyMonthlyCheckoutFixture(t, b, func() time.Time { return now }, func(r *http.Request) (*http.Response, error) {
		payload := `{"id":"txr_fixture","active":true,"inclusive":true,"percentage":25,"livemode":false}`
		var sessionStatus string
		switch r.URL.Path {
		case "/v1/tax_rates/txr_fixture":
		case "/v1/checkout/sessions":
			if !retries.Load() {
				return nil, errors.New("test checkout initially unavailable")
			}
			if err := r.ParseForm(); err != nil {
				return nil, err
			}
			creating <- r.PostForm.Get("client_reference_id")
			select {
			case <-release:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
			sessionStatus = "open"
		case sessionPath:
			sessionStatus = "open"
		case sessionPath + "/expire":
			sessionStatus = "expired"
			expired.Store(true)
		default:
			return nil, errors.New("unexpected Stripe request")
		}
		if sessionStatus != "" {
			body, err := json.Marshal(map[string]any{"id": sessionID, "url": "https://checkout.stripe.com/c/pay/" + sessionID,
				"livemode": false, "mode": "subscription", "status": sessionStatus, "client_reference_id": order, "expires_at": now.Add(time.Hour).Unix()})
			if err != nil {
				return nil, err
			}
			payload = string(body)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(payload))}, nil
	})
	request, _ := placeCompanyFixtureOrder(t, b, "Checkout race fixture", "0", "125", "")
	if err := b.pool.QueryRow(t.Context(), `SELECT id FROM portal_orders WHERE request_id=$1`, request).Scan(&order); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	retries.Store(true)
	started := make(chan error, 1)
	go func() { started <- b.svc.ensureCompanyStripeCheckouts(ctx, order, b.site.URL+"/portal", "en") }()
	select {
	case ref := <-creating:
		if ref != order {
			t.Fatal("checkout referred to another order")
		}
	case <-ctx.Done():
		t.Fatal("checkout did not reach Stripe")
	}
	if _, err := b.pool.Exec(ctx, `INSERT INTO portal_order_ends(order_id,last_month,source,operator_issuer,operator_subject)
 SELECT id,monthly_from,'operator','fixture-issuer','fixture-operator' FROM portal_orders WHERE id=$1`, order); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- b.svc.endCompanyCheckouts(ctx, order) }()
	waitForFixtureDatabaseLock(ctx, t, b.pool, `SELECT EXISTS(SELECT 1 FROM pg_locks WHERE locktype='advisory'
	 AND database=(SELECT oid FROM pg_database WHERE datname=current_database()) AND classid=$2::oid
	 AND objid=hashtext($1)::oid AND objsubid=2 AND NOT granted)`, order, companyCheckoutLock)
	close(release)
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	if err := <-ended; err != nil {
		t.Fatal(err)
	}
	var state string
	err := b.pool.QueryRow(ctx, `SELECT state FROM portal_company_stripe_checkouts WHERE order_id=$1`, order).Scan(&state)
	if err != nil || state != "closed" || !expired.Load() {
		t.Fatalf("cancellation missed the newly created Stripe test checkout: state=%q, expired=%t, err=%v", state, expired.Load(), err)
	}
}

func postCompanyStripeEvent(t *testing.T, b *browserFixture, path, body, secret string, now time.Time) int {
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, b.site.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Stripe-Signature", fixture.Sign([]byte(body), secret, now))
	response, err := b.site.Client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	return response.StatusCode
}

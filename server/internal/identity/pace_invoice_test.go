package identity

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

const invoicePacePath = "/portal/requests/" + proposalRequestID

func invoicePaceFixture(t *testing.T) (*browserFixture, time.Time) {
	t.Helper()
	b := billingFixture(t)
	order := orderForm(t, b, "en")
	order.Set("addon", "statistics:1:75")
	orderPace(t, b, order, "pace-slow")
	completeFixtureOrder(t)
	now := time.Now()
	current := currentMonth(now)
	if _, err := migrationDB(t).Exec(t.Context(), `UPDATE portal_orders SET monthly_from=$1 WHERE request_id=$2`, current, proposalRequestID); err != nil {
		t.Fatal(err)
	}
	if err := b.svc.recordDueCharges(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	if err := b.svc.LinkOrderTerms(checkoutFixtureTerms(fixtureTermsEN, fixtureTermsDA, true)); err != nil {
		t.Fatal(err)
	}
	setPacePurchaseFixture(t, b, false, true)
	return b, current
}

func paceInvoiceForm(t *testing.T, b *browserFixture, pace string) url.Values {
	t.Helper()
	status, body, _ := b.request("GET", invoicePacePath+"?lang=en&pace="+pace, nil, "")
	_, form, ok := strings.Cut(body, `action="`+invoicePacePath+`/pace-change"`)
	form, _, _ = strings.Cut(form, "</form>")
	button := "Order with obligation to pay"
	if pace == "pace-none" {
		button = "End Pace"
	}
	if status != http.StatusOK || !ok || !strings.Contains(form, button) {
		t.Fatalf("the receipt has no Pace confirmation form: %d", status)
	}
	fields := url.Values{"lang": {"en"}}
	for _, field := range []string{"csrf_token", "order", "pace", "pace_review"} {
		fields.Set(field, hostingFormField(t, form, field))
	}
	fields.Set("confirmation", "yes")
	if strings.Contains(form, `type="checkbox" name="terms_accepted" value="yes" required`) {
		fields.Set("terms_accepted", "yes")
	}
	if strings.Contains(form, `type="checkbox" name="early_start" value="yes" required`) {
		fields.Set("early_start", "yes")
	}
	return fields
}

func submitPaceChange(t *testing.T, b *browserFixture, fields url.Values) {
	t.Helper()
	if status, _, _ := b.request("POST", invoicePacePath+"/pace-change", fields, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("Pace confirmation returned %d", status)
	}
}

// TestPaceOrderRequiresAcceptedTerms records no Pace order without the
// customer's consent to the terms. Ending Pace asks for none.
func TestPaceOrderRequiresAcceptedTerms(t *testing.T) {
	b, _ := invoicePaceFixture(t)
	fields := paceInvoiceForm(t, b, "pace-medium")
	if _, page, _ := b.request("GET", invoicePacePath+"?lang=en&pace=pace-medium", nil, ""); !strings.Contains(page, `<form data-consent method="post" action="`+invoicePacePath+`/pace-change"`) {
		t.Fatal("the Pace order form does not wait for its consent")
	}
	if fields.Get("terms_accepted") != "yes" {
		t.Fatal("the Pace order form lacks a required consent to the terms")
	}
	for value, want := range map[string]string{"": "Accept the agreement terms before placing your order", "on": "Accept the agreement terms before placing your order"} {
		fields.Set("terms_accepted", value)
		if status, body, _ := b.request("POST", invoicePacePath+"/pace-change", fields, b.site.URL); status != http.StatusConflict || !strings.Contains(body, want) {
			t.Fatalf("a Pace order with terms_accepted=%q was not refused: %d", value, status)
		}
	}
	var count int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_pace_changes`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("a refused Pace order left %d changes: %v", count, err)
	}
}

func TestInvoicePaceConfirmationPreservesPaidMonthAndReplays(t *testing.T) {
	b, current := invoicePaceFixture(t)
	fields := paceInvoiceForm(t, b, "pace-medium")
	submitPaceChange(t, b, fields)
	// A form opened before the terms box existed can still be retried.
	fields.Del("terms_accepted")
	submitPaceChange(t, b, fields)

	acknowledgeFixturePace(t, b, fields.Get("order"))
	var count int
	var starts time.Time
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*),min(n.effective_month)
 FROM portal_pace_agreements p LEFT JOIN portal_pace_notice_receipts n ON n.change_id=p.id
 WHERE p.order_id=$1`, fields.Get("order")).Scan(&count, &starts); err != nil || count != 1 {
		t.Fatalf("accepted changes = %d, want one: %v", count, err)
	}
	for i := 0; i < 2; i++ {
		if err := b.svc.recordDueCharges(t.Context(), starts.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	for period, want := range map[string]int64{monthPeriod(current): 67400, monthPeriod(starts): 167400} {
		var got int64
		if err := b.pool.QueryRow(t.Context(), `SELECT gross_minor FROM portal_order_charges
 WHERE order_id=$1 AND period=$2`, fields.Get("order"), period).Scan(&got); err != nil || got != want {
			t.Errorf("%s charge = %d, want %d: %v", period, got, want, err)
		}
	}
}

func TestInvoicePaceConfirmationSendsTheAgreedTermsOnce(t *testing.T) {
	b, _ := invoicePaceFixture(t)
	sender := mailFixture(t, b)
	before := len(deliverFixtureMail(t, b, sender))
	fields := paceInvoiceForm(t, b, "pace-medium")
	submitPaceChange(t, b, fields)
	if err := b.svc.LinkOrderTerms(checkoutFixtureTerms("Different approved terms for a later order.", fixtureTermsDA, true)); err != nil {
		t.Fatal(err)
	}
	submitPaceChange(t, b, fields)
	messages := deliverFixtureMail(t, b, sender)
	if len(messages) != before+1 {
		t.Fatalf("a confirmed amendment sent %d messages, want one", len(messages)-before)
	}
	confirmation := messages[before]
	for _, want := range []string{"Medium Pace", "1,674 DKK", "withdraw", fixtureTermsEN, fixtureTermsDA} {
		if !strings.Contains(confirmation.Body, want) {
			t.Errorf("the confirmation did not contain %q", want)
		}
	}
	if strings.Contains(confirmation.Body, "Different approved terms") {
		t.Fatal("the confirmation used terms from a later order")
	}
	if again := deliverFixtureMail(t, b, sender); len(again) != len(messages) {
		t.Fatal("replaying the mail worker sent the amendment again")
	}
}

func TestInvoicePaceWithdrawalRestoresTheEarlierPlan(t *testing.T) {
	b, _ := invoicePaceFixture(t)
	fields := paceInvoiceForm(t, b, "pace-medium")
	submitPaceChange(t, b, fields)
	status, body, _ := b.request("GET", invoicePacePath+"?lang=en", nil, "")
	_, form, ok := strings.Cut(body, `action="`+invoicePacePath+`/pace-change/withdrawal"`)
	form, _, _ = strings.Cut(form, "</form>")
	if status != http.StatusOK || !ok || !strings.Contains(form, "Confirm withdrawal") {
		t.Fatalf("the receipt doesn't let the customer withdraw: %d", status)
	}
	withdraw := url.Values{"lang": {"en"}, "confirmation": {"yes"}, "name": {"Fictional Buyer"}}
	for _, field := range []string{"csrf_token", "order", "change"} {
		withdraw.Set(field, hostingFormField(t, form, field))
	}
	for i := 0; i < 2; i++ {
		if status, _, _ := b.request("POST", invoicePacePath+"/pace-change/withdrawal", withdraw, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("withdrawal attempt %d returned %d", i+1, status)
		}
	}
	fresh := paceInvoiceForm(t, b, "pace-medium")
	if fresh.Get("pace_review") == fields.Get("pace_review") {
		t.Fatal("the withdrawn agreement was offered again under its old confirmation key")
	}
	// A browser may retry the original POST after the withdrawal. It cannot
	// schedule the withdrawn change again.
	submitPaceChange(t, b, fields)
	var starts time.Time
	if err := b.pool.QueryRow(t.Context(), `SELECT effective_month FROM portal_pace_agreements WHERE id=$1`, withdraw.Get("change")).Scan(&starts); err != nil {
		t.Fatal(err)
	}
	if err := b.svc.recordDueCharges(t.Context(), starts.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var amount int64
	if err := b.pool.QueryRow(t.Context(), `SELECT gross_minor FROM portal_order_charges
 WHERE order_id=$1 AND period=$2`, fields.Get("order"), monthPeriod(starts)).Scan(&amount); err != nil || amount != 67400 {
		t.Fatalf("after withdrawal, the charge was %d, want the earlier total 67400: %v", amount, err)
	}
	var receipts int
	for _, msg := range deliverFixtureMail(t, b, mailFixture(t, b)) {
		if msg.Subject == "Pace withdrawal receipt" {
			if !strings.Contains(msg.Body, "Name: Fictional Buyer") || !strings.Contains(msg.Body, "Your Slow Pace agreement applies.") || !strings.Contains(msg.Body, withdraw.Get("order")) || !strings.Contains(msg.Body, "(Danish time, UTC+0") {
				t.Fatal("the receipt does not state who withdrew from what and when")
			}
			receipts++
		}
	}
	if receipts != 1 {
		t.Fatalf("withdrawal confirmation messages = %d, want one", receipts)
	}
}

func TestInvoicePaceConfirmationRechecksConcurrentQuotes(t *testing.T) {
	b, _ := invoicePaceFixture(t)
	first, second := paceInvoiceForm(t, b, "pace-medium"), paceInvoiceForm(t, b, "pace-fast")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	db := migrationDB(t)
	lock := blockFixtureProposalWrite(ctx, t, db)
	type result struct {
		status   int
		location string
	}
	send := func(form url.Values, results chan<- result) {
		status, _, headers := b.request("POST", invoicePacePath+"/pace-change", form, b.site.URL)
		results <- result{status, headers.Get("Location")}
	}
	initial, subsequent := make(chan result, 1), make(chan result, 1)
	go send(first, initial)
	waitForFixtureProposalWrite(ctx, t, db, proposalRequestID)
	go send(second, subsequent)
	waitForFixtureDatabaseLock(ctx, t, db, bothWaiting, proposalRequestID)
	if err := lock.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	one, two := <-initial, <-subsequent
	if one.status != 303 || strings.Contains(one.location, "pace-review=changed") ||
		two.status != 303 || !strings.Contains(two.location, "pace-review=changed") {
		t.Fatalf("the competing quotes were not distinguished: %v, %v", one, two)
	}
	path, _, _ := strings.Cut(two.location, "#")
	if status, body, _ := b.request("GET", path, nil, ""); status != http.StatusOK ||
		!strings.Contains(body, "The price or start date changed") || !strings.Contains(body, "Medium Pace starts") {
		t.Fatal("a stale competing quote did not explain the new state")
	}
	var count int
	var addon string
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*),min(addon_id) FROM portal_pace_agreements`).Scan(&count, &addon); err != nil || count != 1 || addon != "pace-medium" {
		t.Fatalf("accepted %d changes for %s, want only Medium Pace: %v", count, addon, err)
	}
}

func TestEarlierHostingEndSupersedesPaceReceipt(t *testing.T) {
	b, current := invoicePaceFixture(t)
	giveHostingNotice(t, b, current.AddDate(0, 1, 0))
	submitPaceChange(t, b, paceInvoiceForm(t, b, endPaceID))
	addon, _ := addonEndForm(t, b, "statistics")
	if status, _, _ := b.request("POST", invoicePacePath+"/addon-end", addon, b.site.URL); status != 303 {
		t.Fatal("add-on end", status)
	}
	if !strings.Contains(receipt(t, b, "en"), "Your monthly total from then is 99 DKK") {
		t.Error("the Pace line still includes the ended add-on")
	}
	end := clientEndForm(t, b, "en", monthPeriod(current))
	if status, _, _ := b.request("POST", clientEndPath, end, b.site.URL); status != 303 {
		t.Fatal("hosting end", status)
	}
	if strings.Contains(receipt(t, b, "en"), "Your monthly total from then is") {
		t.Fatal("the Pace line still promises a charge after the earlier hosting end")
	}
}

func TestInvoicePaceEndKeepsHostingAndTheOtherAddon(t *testing.T) {
	b, current := invoicePaceFixture(t)
	upgrade := paceInvoiceForm(t, b, "pace-medium")
	submitPaceChange(t, b, upgrade)
	// Reproduce a purchase whose withdrawal window crossed the next renewal.
	// Its schedule must stay canceled even when that later month arrives.
	upgradeMonth := current.AddDate(0, 2, 0)
	if _, err := migrationDB(t).Exec(t.Context(), `UPDATE portal_pace_agreements SET effective_month=$1 WHERE order_id=$2`,
		upgradeMonth, upgrade.Get("order")); err != nil {
		t.Fatal(err)
	}
	fields := paceInvoiceForm(t, b, "pace-none")
	submitPaceChange(t, b, fields)
	next := current.AddDate(0, 1, 0)
	if err := b.svc.recordDueCharges(t.Context(), upgradeMonth.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	for period, want := range map[string]int64{monthPeriod(current): 67400, monthPeriod(next): 17400, monthPeriod(upgradeMonth): 17400} {
		var got int64
		if err := b.pool.QueryRow(t.Context(), `SELECT gross_minor FROM portal_order_charges
 WHERE order_id=$1 AND period=$2`, fields.Get("order"), period).Scan(&got); err != nil || got != want {
			t.Errorf("%s charge after ending Pace = %d, want %d: %v", period, got, want, err)
		}
	}
	var noTier bool
	if err := b.pool.QueryRow(t.Context(), `SELECT addon_id IS NULL AND gross_minor=17400
 FROM public.portal_pace_pricing($1,$2,$3)`, fields.Get("order"), monthPeriod(upgradeMonth), upgradeMonth.Add(time.Hour)).
		Scan(&noTier); err != nil || !noTier {
		t.Fatalf("the canceled upgrade reappeared in funding: %v", err)
	}
	var receipts int
	for _, msg := range deliverFixtureMail(t, b, mailFixture(t, b)) {
		if msg.Subject == "Pace cancellation confirmation" && strings.Contains(msg.Body, "174 DKK") {
			receipts++
		}
	}
	if receipts != 1 {
		t.Fatalf("Pace cancellation confirmations = %d, want one", receipts)
	}
}

func TestInvoicePaceChangedTermsRequireAFreshReview(t *testing.T) {
	b, _ := invoicePaceFixture(t)
	fields := paceInvoiceForm(t, b, "pace-medium")
	if err := b.svc.LinkOrderTerms(checkoutFixtureTerms("Different approved terms for a later order.", fixtureTermsDA, true)); err != nil {
		t.Fatal(err)
	}
	status, _, headers := b.request("POST", invoicePacePath+"/pace-change", fields, b.site.URL)
	if status != 303 || !strings.Contains(headers.Get("Location"), "pace-review=changed") {
		t.Fatalf("the stale review was not returned to pricing: %d", status)
	}
	var count int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_pace_agreements`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("stale terms produced %d agreements: %v", count, err)
	}
}

func TestInvoicePaceCanEndWhileNewOrdersArePaused(t *testing.T) {
	b, _ := invoicePaceFixture(t)
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-medium"))
	names := append(acceptanceFlagNames(), "portal-invoice-billing", "portal-order-intake-paused")
	values := make([]any, len(names))
	for i := range values {
		values[i] = true
	}
	setFixturePortalFlags(t, b, names, values)
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-none"))
	if page := mustPage(t, b, invoicePacePath+"?lang=en"); !strings.Contains(page, "Pace ends from") {
		t.Fatal("the customer could not end Pace while new orders were paused")
	}
}

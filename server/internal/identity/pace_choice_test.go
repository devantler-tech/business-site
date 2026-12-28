package identity

// cspell:words begynder betales bestilte derefter fortrydes ordren måneden færdigt månedspris ydelsen udført

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// orderWithCheckoutPace places a hosted order with Medium Pace chosen at checkout.
func orderWithCheckoutPace(t *testing.T) (*browserFixture, url.Values) {
	t.Helper()
	b := billingFixture(t)
	path := "/portal/requests/" + proposalRequestID
	for lang, facts := range map[string][]string{
		"en": {"<dt>Medium Pace</dt><dd>1,500 DKK a month once the project is complete</dd>", "Until then it costs nothing.", "174 DKK a month", `Monthly total with Pace</dt><dd class="checkout-total">1,674 DKK a month`, "my right to withdraw ends once the service is fully performed"},
		"da": {"<dt>Medium Pace</dt><dd>1.500 DKK om måneden, når projektet er færdigt</dd>", "Indtil da koster det ikke noget.", "174 DKK om måneden", `Samlet månedspris med Pace</dt><dd class="checkout-total">1.674 DKK om måneden`, "fortrydelsesretten ophører, når ydelsen er helt udført"},
	} {
		page := mustPage(t, b, path+"?lang="+lang+"&pace=pace-medium&addon=statistics")
		for _, fact := range facts {
			if !strings.Contains(page, fact) {
				t.Errorf("%s: checkout omits %q", lang, fact)
			}
		}
	}
	status, body, _ := b.request(http.MethodGet, path+"?lang=en&pace=pace-medium&addon=statistics", nil, "")
	form := checkoutFormFields(t, status, body, "en")
	if form.Get("pace_early_start") != "yes" {
		t.Fatal("checkout does not require the request to start Pace")
	}
	form.Set("collection", "invoice")
	form["addon"] = []string{"pace-medium:1:1500", "statistics:1:75"}
	refused := url.Values{}
	copyForm(refused, form)
	refused.Del("pace_early_start")
	if status, _, _ := b.request(http.MethodPost, path+"/orders", refused, b.site.URL); status != http.StatusConflict {
		t.Fatalf("Pace without the request to start it returned %d", status)
	}
	for range 2 { // a retry keeps the order
		if status, _, _ := b.request(http.MethodPost, path+"/orders", form, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("the order with Pace returned %d", status)
		}
	}
	var mail string
	if err := b.pool.QueryRow(t.Context(), `SELECT body FROM portal_mail_outbox WHERE body LIKE '%Medium Pace%'`).Scan(&mail); err != nil ||
		!strings.Contains(mail, "Monthly total once Pace has started: 1,674 DKK") || !strings.Contains(mail, "You asked for Pace to start on that date") {
		t.Fatalf("the confirmation omits the Pace agreement: %v", err)
	}
	return b, form
}

func paceAgreements(t *testing.T, b *browserFixture) (count int, addon, month string, monthly int64) {
	t.Helper()
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*),coalesce(min(addon_id),''),coalesce(min(to_char(effective_month,'YYYY-MM')),''),coalesce(min(monthly_minor),0)
 FROM portal_pace_agreements`).Scan(&count, &addon, &month, &monthly); err != nil {
		t.Fatal(err)
	}
	return count, addon, month, monthly
}

// startedPaceChoices runs the invoice worker and counts the agreements after it.
func startedPaceChoices(t *testing.T, b *browserFixture) int {
	t.Helper()
	if err := b.svc.syncPaceChoices(t.Context(), "invoice", ""); err != nil {
		t.Fatal(err)
	}
	count, _, _, _ := paceAgreements(t, b)
	return count
}

func monthCharge(t *testing.T, b *browserFixture, month time.Time) int64 {
	t.Helper()
	if err := b.svc.recordDueCharges(t.Context(), month.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var gross int64
	if err := b.pool.QueryRow(t.Context(), `SELECT gross_minor FROM portal_order_charges WHERE period=$1`, monthPeriod(month)).Scan(&gross); err != nil {
		t.Fatal(err)
	}
	return gross
}

func TestCheckoutPaceCostsNothingBeforeCompletion(t *testing.T) {
	b, _ := orderWithCheckoutPace(t)
	if count := startedPaceChoices(t, b); count != 0 {
		t.Fatal("Pace started before the project was complete")
	}
	next := currentMonth(time.Now()).AddDate(0, 1, 0)
	if gross := monthCharge(t, b, next); gross != 17400 {
		t.Fatalf("an unfinished project was charged %d, want hosting and statistics only", gross)
	}
	if page := mustPage(t, b, invoicePacePath+"?lang=en"); !strings.Contains(page, "You ordered Medium Pace at 1,500 DKK a month including VAT. It starts, and is paid for, from the 1st of the month after the project is marked complete.") {
		t.Fatal("the order does not say when the chosen Pace starts")
	}
	// A project that takes longer starts Pace after its own completion.
	completeFixtureOrder(t)
	if err := b.svc.syncPaceChoices(t.Context(), "invoice", ""); err != nil {
		t.Fatal(err)
	}
	if count, _, month, _ := paceAgreements(t, b); count != 1 || month != monthPeriod(next.AddDate(0, 1, 0)) {
		t.Fatalf("agreements=%d start=%s, want the first month not yet charged", count, month)
	}
}

func TestCompletingTheProjectStartsCheckoutPace(t *testing.T) {
	b, _ := orderWithCheckoutPace(t)
	b.signOut()
	configureOperatorBrowser(t, b)
	path := "/portal/operator/requests/" + proposalRequestID
	page := mustPage(t, b, path+"?lang=en")
	if !strings.Contains(page, "The client ordered Medium Pace at 1,500 DKK a month.") {
		t.Fatal("the operator does not see the waiting Pace")
	}
	// Completing the project starts a paid service, so the button says so.
	for lang, facts := range map[string][]string{
		"en": {"This completes the work in the order and can’t be undone. The Medium Pace the client ordered with the project then starts", "Mark the whole project complete"},
		"da": {"Dette afslutter arbejdet i ordren og kan ikke fortrydes. Derefter begynder Medium Pace, som kunden bestilte sammen med projektet", "Markér hele projektet som færdigt"},
	} {
		translated := mustPage(t, b, path+"?lang="+lang)
		for _, fact := range facts {
			if !strings.Contains(translated, fact) {
				t.Errorf("%s: the operator page omits %q", lang, fact)
			}
		}
	}
	form := workNativeForm(t, page, "requests/"+proposalRequestID+"/order-completion")
	for range 2 { // completing again starts nothing twice
		if status, _, _ := b.request(http.MethodPost, path+"/order-completion", form, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("completion returned %d", status)
		}
	}
	next := currentMonth(time.Now()).AddDate(0, 1, 0)
	if count, addon, month, monthly := paceAgreements(t, b); count != 1 || addon != "pace-medium" || month != monthPeriod(next) || monthly != 167400 {
		t.Fatalf("agreements=%d %s from %s at %d", count, addon, month, monthly)
	}
	var body string
	if err := b.pool.QueryRow(t.Context(), `SELECT mail_body FROM portal_pace_agreements`).Scan(&body); err != nil ||
		!strings.Contains(body, "therefore starts on 1 "+next.Format("January 2006")) || !strings.Contains(body, "monthly total is 1,674 DKK") {
		t.Fatalf("the email does not state the start and the price: %v %s", err, body)
	}
	if gross := monthCharge(t, b, next); gross != 167400 {
		t.Fatalf("the first Pace month charged %d", gross)
	}
}

func TestCheckoutPaceEndedBeforeCompletionNeverStarts(t *testing.T) {
	b, _ := orderWithCheckoutPace(t)
	if err := b.svc.LinkOrderTerms(checkoutFixtureTerms(fixtureTermsEN, fixtureTermsDA, true)); err != nil {
		t.Fatal(err)
	}
	setPacePurchaseFixture(t, b, false, true)
	submitPaceChange(t, b, paceInvoiceForm(t, b, endPaceID))
	completeFixtureOrder(t)
	if err := b.svc.syncPaceChoices(t.Context(), "invoice", ""); err != nil {
		t.Fatal(err)
	}
	if count, addon, _, monthly := paceAgreements(t, b); count != 1 || addon != endPaceID || monthly != 17400 {
		t.Fatalf("agreements=%d %s at %d, want only the ending", count, addon, monthly)
	}
}

func TestCheckoutPaceEndsWithTheOrder(t *testing.T) {
	b, _ := orderWithCheckoutPace(t)
	completeFixtureOrder(t)
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_order_withdrawals(order_id,client_issuer,client_subject)
 SELECT id,client_issuer,client_subject FROM portal_orders`)
	if count := startedPaceChoices(t, b); count != 0 {
		t.Fatal("a withdrawn order started Pace")
	}
}

func TestCheckoutPaceOnACardWaitsForTheFirstRenewal(t *testing.T) {
	b, recorder, _, renewal := openCardPaceFixture(t)
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_order_pace_choices(order_id,addon_id,addon_minor,early_start_at,lang,portal,terms_sha256)
 SELECT id,'pace-slow',50000,placed_at,'en','https://portal.invalid/portal',repeat('a',64) FROM portal_orders`)
	fixtureExec(t, owner, `UPDATE portal_orders SET monthly_from=$1`, renewal)
	if err := b.svc.SyncCardPace(t.Context()); err != nil || len(recorder.calls) != 0 {
		t.Fatalf("Pace reached a subscription that has not renewed: %v, %d calls", err, len(recorder.calls))
	}
	fixtureExec(t, owner, `UPDATE portal_orders SET monthly_from=$1`, renewal.AddDate(0, -1, 0))
	syncCardPaceTwice(t, b)
	if len(recorder.calls) != 1 || !recorder.calls[0].RenewAt.Equal(renewal) {
		t.Fatalf("the completed project's Pace reached Stripe %d times", len(recorder.calls))
	}
	if count, addon, month, monthly := paceAgreements(t, b); count != 1 || addon != "pace-slow" || month != monthPeriod(renewal) || monthly != 62500 {
		t.Fatalf("agreements=%d %s from %s at %d", count, addon, month, monthly)
	}
}

// Cards renew at midnight UTC. A project completed just after midnight in
// Denmark belongs to the new month, so its Pace waits for the month after.
func TestCheckoutPaceOnACardCountsCompletionInTheDanishMonth(t *testing.T) {
	b, recorder, clock, renewal := openCardPaceFixture(t)
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_order_pace_choices(order_id,addon_id,addon_minor,early_start_at,lang,portal,terms_sha256)
 SELECT id,'pace-slow',50000,placed_at,'en','https://portal.invalid/portal',repeat('a',64) FROM portal_orders`)
	*clock = renewal.Add(-30 * time.Minute)
	fixtureExec(t, owner, `UPDATE portal_order_completions SET completed_at=$1`, *clock)
	if err := b.svc.SyncCardPace(t.Context()); err != nil || len(recorder.calls) != 0 {
		t.Fatalf("Pace reached Stripe in the month of completion: %v, %d calls", err, len(recorder.calls))
	}
	if count, _, month, _ := paceAgreements(t, b); count != 1 || month != monthPeriod(renewal.AddDate(0, 1, 0)) {
		t.Fatalf("agreements=%d from %s", count, month)
	}
}

func TestCheckoutPaceOnACardCanBeEndedBeforeTheFirstRenewal(t *testing.T) {
	b, recorder, clock, renewal := openCardPaceFixture(t)
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_order_pace_choices(order_id,addon_id,addon_minor,early_start_at,lang,portal,terms_sha256)
 SELECT id,'pace-slow',50000,placed_at,'en','https://portal.invalid/portal',repeat('a',64) FROM portal_orders`)
	fixtureExec(t, owner, `UPDATE portal_orders SET monthly_from=$1`, renewal)
	if page := mustPage(t, b, invoicePacePath+"?lang=en"); !strings.Contains(page, "You ordered Slow Pace at 500 DKK a month") {
		t.Fatal("the customer cannot see the Pace ordered at checkout")
	}
	submitPaceChange(t, b, paceInvoiceForm(t, b, endPaceID))
	*clock = renewal.Add(time.Hour)
	if err := b.svc.SyncCardPace(t.Context()); err != nil || len(recorder.calls) != 0 {
		t.Fatalf("Pace that never started reached Stripe: %v, %d calls", err, len(recorder.calls))
	}
	if count, addon, _, monthly := paceAgreements(t, b); count != 1 || addon != endPaceID || monthly != 12500 {
		t.Fatalf("agreements=%d %s at %d", count, addon, monthly)
	}
	if status := cardPaceInvoice(t, b, orderID(t, b), renewal, *clock, 12500); status != http.StatusOK || chargeStates(t, b)[monthPeriod(renewal)] != "settled" {
		t.Fatalf("the hosting month was not recorded: %d", status)
	}
}

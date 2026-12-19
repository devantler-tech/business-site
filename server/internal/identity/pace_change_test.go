package identity

import (
	"strings"
	"testing"
	"time"
)

func TestHostedPaceChangeReview(t *testing.T) {
	b := billingFixture(t)
	path := "/portal/requests/" + proposalRequestID
	f := orderForm(t, b, "en")
	f["addon"] = []string{"pace-slow:1:500", "statistics:1:75"}
	if status, _, _ := b.request("POST", path+"/orders", f, b.site.URL); status != 303 {
		t.Fatalf("order returned %d", status)
	}
	month := currentMonth(time.Now())
	if _, err := migrationDB(t).Exec(t.Context(), `UPDATE portal_orders SET monthly_from=$1 WHERE request_id=$2`, month, proposalRequestID); err != nil {
		t.Fatal(err)
	}
	if status, body, _ := b.request("GET", path+"?lang=en&pace=pace-medium", nil, ""); status != 200 || strings.Contains(body, `id="pace-review"`) {
		t.Fatalf("the receipt showed a Pace change with the offer unpublished: %d", status)
	}
	if err := b.svc.LinkOrderTerms(checkoutFixtureTerms(fixtureTermsEN, fixtureTermsDA, true)); err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"en", "da"} {
		review := receiptPaceReview(t, b, path, lang)
		for _, want := range []string{`name="pace"`, `value="pace-medium" selected>Medium Pace · 1500 DKK`, "674 DKK", "1674 DKK", `<time datetime="`, fixtureTermsDA} {
			if !strings.Contains(review, want) {
				t.Errorf("the %s Pace review is missing %q", lang, want)
			}
		}
	}
	triageSignIn(t, b, "other-pace-client", "other-pace-workspace", "client")
	if status, body, _ := b.request("GET", path+"?lang=en&pace=pace-medium", nil, ""); status != 404 || strings.Contains(body, `id="pace-review"`) {
		t.Fatalf("the Pace review disclosed another customer's order: %d", status)
	}
}

// receiptPaceReview reads the medium Pace change review on the order receipt.
func receiptPaceReview(t *testing.T, b *browserFixture, path, lang string) string {
	t.Helper()
	status, body, _ := b.request("GET", path+"?lang="+lang+"&pace=pace-medium", nil, "")
	if status != 200 {
		t.Fatalf("the %s receipt returned %d", lang, status)
	}
	reviewStart := strings.Index(body, `id="pace-review"`)
	if reviewStart < 0 {
		t.Fatalf("the %s receipt has no Pace review", lang)
	}
	review, _, _ := strings.Cut(body[reviewStart:], "</section>")
	return review
}

func TestInvoicePaceAmendmentIsUnavailableOnCardCheckout(t *testing.T) {
	b, _ := cardOrderFixture(t, 0, 12500)
	placeCardOrder(t, b)
	if err := b.svc.LinkOrderTerms(checkoutFixtureTerms(fixtureTermsEN, fixtureTermsDA, true)); err != nil {
		t.Fatal(err)
	}
	path := "/portal/requests/" + proposalRequestID + "?lang=en&pace=pace-slow"
	month := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := migrationDB(t).Exec(t.Context(), `UPDATE portal_orders SET monthly_from=$1 WHERE request_id=$2`, month, proposalRequestID); err != nil {
		t.Fatal(err)
	}
	if status, body, _ := b.request("GET", path, nil, ""); status != 200 || strings.Contains(body, `id="pace-review"`) {
		t.Fatalf("the receipt offered a change without an active subscription: %d", status)
	}
	event := map[string]any{"id": "cs_test_1", "mode": "subscription", "payment_status": "no_payment_required", "subscription": "sub_pace_fixture"}
	if status := sendEvent(t, b, "evt_pace_checkout", "checkout.session.completed", event, webhookSecret); status != 200 {
		t.Fatalf("fixture subscription returned %d", status)
	}
	cfg := *b.svc.cardBilling()
	cfg.Now = func() time.Time { return time.Date(2027, 1, 31, 23, 30, 0, 0, time.UTC) }
	if err := b.svc.EnableCardBilling(cfg); err != nil {
		t.Fatal(err)
	}
	status, body, _ := b.request("GET", path, nil, "")
	if status != 200 || strings.Contains(body, `id="pace-review"`) {
		t.Fatalf("the card order showed invoice-only Pace changes: %d", status)
	}
}

func TestPaceChangeQuotePreservesRecordedMonthsAndOtherAddons(t *testing.T) {
	month := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	january := month.AddDate(0, 1, 0)
	o := projectOrder{
		MonthlyMinor: 67400,
		Addons: []orderAddon{
			{ID: "pace-slow", Kind: "monthly", Quantity: 1, UnitMinor: 50000},
			{ID: "statistics", Kind: "monthly", Quantity: 1, UnitMinor: 7500, LastMonth: &january},
		},
		Charges: []orderCharge{
			{Period: "acceptance", GrossMinor: 50000},
			{Period: "2026-12", GrossMinor: 62400},
			{Period: "2027-01", GrossMinor: 67400},
		},
	}
	r := quotePaceChange(o, "website", month, []string{"pace-medium"}, true, false)
	if r.Selected == nil || r.Selected.ID != "pace-medium" || r.CurrentMinor != 62400 || r.NewMinor != 159900 || r.Starts() != "2027-02" {
		t.Fatalf("quote = %+v, want the recorded December price and the February total without statistics", r)
	}
	if r.StartsLabel("da") != "februar 2027" || r.StartsLabel("en") != "February 2027" {
		t.Fatal("the first charged month should be readable in both languages")
	}
	for _, invalid := range [][]string{{"statistics"}, {"pace-unknown"}, {"pace-slow"}, {"pace-medium", "pace-fast"}} {
		if r := quotePaceChange(o, "website", month, invalid, true, false); r.Selected != nil || r.NewMinor != 0 {
			t.Errorf("selection %q produced a quote", invalid)
		}
	}
	o.Addons[0].LastMonth = &january
	if r := quotePaceChange(o, "website", month, []string{"pace-slow"}, true, false); r.Selected == nil || r.NewMinor != 59900 {
		t.Fatalf("a customer can restart ended Pace, quote = %+v", r)
	}
}

func TestCardPaceQuoteAllowsTimeToApplyTheAgreedEnding(t *testing.T) {
	renewal := time.Date(2027, 5, 1, 0, 0, 0, 0, time.UTC)
	o := projectOrder{
		Collection: "card", MonthlyMinor: 59900,
		Addons: []orderAddon{{ID: "pace-slow", Kind: "monthly", Quantity: 1, UnitMinor: 50000}},
	}
	for _, tc := range []struct {
		timeBeforeRenewal time.Duration
		wantMonth         string
	}{
		{15 * time.Minute, "2027-05"},
		{4 * time.Minute, "2027-06"},
	} {
		quote := quotePaceChange(o, "website", renewal.Add(-tc.timeBeforeRenewal), []string{endPaceID}, false, true)
		if !quote.Ending() || quote.Starts() != tc.wantMonth || quote.NewMinor != 9900 {
			t.Fatalf("ending %v before renewal had month %s and amount %d", tc.timeBeforeRenewal, quote.Starts(), quote.NewMinor)
		}
	}
}

// The sentence beside the new monthly total names the month the quote charges
// first, and its "you can end Pace" holds: the portal offers that end.
func TestPaceChangeTermStatesTheQuotedRule(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	o := projectOrder{
		MonthlyMinor: 59900,
		Addons:       []orderAddon{{ID: "pace-slow", Kind: "monthly", Quantity: 1, UnitMinor: 50000}},
		Charges:      []orderCharge{{Period: "2026-12", GrossMinor: 59900}, {Period: "2027-01", GrossMinor: 59900}},
	}
	quote := quotePaceChange(o, "website", now, []string{"pace-medium"}, true, false)
	if quote.Selected == nil || quote.Starts() != "2027-02" {
		t.Fatalf("quote = %+v, want pace-medium from February", quote)
	}
	quote.Terms = &orderTermsCopy{}
	for _, lang := range []string{"en", "da"} {
		w := monthlyWordingFor(lang)
		page, mail := quote.Term(lang), paceChangeTerm(lang, quote, true)
		for _, term := range []string{page, mail} {
			if !strings.Contains(term, quote.StartsLabel(lang)) {
				t.Errorf("%s: %q does not name the first charged month %s", lang, term, quote.StartsLabel(lang))
			}
		}
		if !strings.HasSuffix(page, w.paceEnd) || !strings.HasSuffix(mail, w.paceEndInMail) {
			t.Errorf("%s: the page and the confirmation do not say where Pace is ended", lang)
		}
		if _, body := paceConfirmationMail(quote, now, lang, "https://portal.example", "r1"); !strings.Contains(body, mail) {
			t.Errorf("%s: the confirmation omits how long the new Pace runs and how it ends", lang)
		}
	}
	later := quotePaceChange(o, "website", now, []string{endPaceID}, false, true)
	if !later.Ending() || later.StartsLabel("en") == "" {
		t.Fatal("the term promises an end on the request, but the portal offers none")
	}
	if _, body := paceConfirmationMail(later, now, "en", "https://portal.example", "r1"); strings.Contains(body, monthlyWordingFor("en").paceEndInMail) {
		t.Error("ending Pace should not describe a new running Pace")
	}
}

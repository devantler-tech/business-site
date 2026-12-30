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
	f["addon"] = []string{"statistics:1:75"}
	orderPace(t, b, f, "pace-slow")
	completeFixtureOrder(t)
	addonEnd := func(id string) string { return `&amp;end=` + id + `"` }
	if _, body, _ := b.request("GET", path+"?lang=en", nil, ""); !strings.Contains(body, addonEnd("pace-slow")) || !strings.Contains(body, addonEnd("statistics")) {
		t.Fatal("the receipt does not offer to end each add-on before Pace can be changed")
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
	for _, purchases := range []bool{false, true} {
		setPacePurchaseFixture(t, b, false, purchases)
		endPace := `pace=pace-none#pace-review"`
		_, body, _ := b.request("GET", path+"?lang=en", nil, "")
		if strings.Count(body, endPace) != 1 || strings.Contains(body, `<option value="pace-none">`) || strings.Contains(body, addonEnd("pace-slow")) || !strings.Contains(body, addonEnd("statistics")) {
			t.Fatalf("with Pace purchases %v, the receipt must offer exactly one way to end Pace", purchases)
		}
	}
	for _, lang := range []string{"en", "da"} {
		review := receiptPaceReview(t, b, path, lang)
		if !strings.Contains(review, `<details name="pace" id="change-plan">`) || !strings.Contains(review, `<details name="pace" open>`) {
			t.Fatal("choosing a plan and confirming it must be separate steps")
		}
		for _, want := range []string{`name="pace"`, `value="pace-medium" selected>Medium Pace · ` + dkk(lang, 1500), "674 DKK", dkk(lang, 1674), `<time datetime="`, fixtureTermsDA} {
			if !strings.Contains(review, want) {
				t.Errorf("the %s Pace review is missing %q", lang, want)
			}
		}
		if strings.Contains(review, danishTermsNote) != (lang == "en") {
			t.Errorf("the %s Pace review must explain the Danish terms only beside the English ones", lang)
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

func TestCardPaceEndingKeepsTheNextRenewal(t *testing.T) {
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
		{cardPaceConfirmationLeadTime, "2027-05"},
		{4 * time.Minute, "2027-05"},
	} {
		quote := quotePaceChange(o, "website", renewal.Add(-tc.timeBeforeRenewal), []string{endPaceID}, false, true)
		if !quote.Ending() || quote.Starts() != tc.wantMonth || quote.NewMinor != 9900 {
			t.Fatalf("ending %v before renewal had month %s and amount %d", tc.timeBeforeRenewal, quote.Starts(), quote.NewMinor)
		}
	}
}

// The sentence beside the new monthly total names the month the quote charges
// first, and its "you can end Pace" holds once the change is recorded: the
// portal then offers that end and quotes the month Pace ends from.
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
		page, mail := quote.Term(lang), paceChangeTerm(lang, true)
		if page != w.paceUntil+" "+w.paceEnd {
			t.Errorf("%s: the review must describe the plan duration and how to end it without promising a start month: %q", lang, page)
		}
		if mail != w.paceUntil+" "+w.paceEndInMail {
			t.Errorf("%s: the confirmation term is %q", lang, mail)
		}
		start := "The agreement begins in "
		if lang == "da" {
			start = "Aftalen begynder i "
		}
		_, body := paceConfirmationMail(quote, saleVAT{Treatment: vatDanish}, lang, "https://portal.example", "r1")
		if !strings.Contains(body, mail) || !strings.Contains(body, start+quote.StartsLabel(lang)) ||
			strings.Count(body, quote.StartsLabel(lang)) != 1 {
			t.Errorf("%s: the confirmation must state the start month once and how the new Pace runs and ends", lang)
		}
		other := quote
		other.EffectiveMonth = quote.EffectiveMonth.AddDate(0, 1, 0)
		if quote.Fingerprint("o1", lang, o.VAT) == other.Fingerprint("o1", lang, o.VAT) {
			t.Errorf("%s: the review fingerprint ignores the start month", lang)
		}
	}
	// The accepted change is now the plan in force for February.
	o.PaceChanges = []orderPaceChange{{ID: "c1", Addon: "pace-medium", AddonMinor: 150000, MonthlyMinor: quote.NewMinor, EffectiveMonth: quote.EffectiveMonth, Accepted: now}}
	later := quotePaceChange(o, "website", quote.EffectiveMonth.AddDate(0, 0, 10), []string{endPaceID}, false, true)
	if later.Selected == nil || !later.Ending() || later.Starts() != "2027-03" || later.NewMinor != 9900 {
		t.Fatalf("the term promises an end on the request, quote = %+v", later)
	}
	if _, body := paceConfirmationMail(later, saleVAT{Treatment: vatDanish}, "en", "https://portal.example", "r1"); strings.Contains(body, monthlyWordingFor("en").paceUntil) {
		t.Error("ending Pace should not describe a new running Pace")
	}
}

// Ending a purchase that awaits receipt can take effect a month before that
// purchase could start, so choosing the ending must not move the stated start.
func TestPendingPaceKeepsItsEarliestMonthWhileEndingIsReviewed(t *testing.T) {
	now := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	o := projectOrder{
		MonthlyMinor: 59900,
		Charges:      []orderCharge{{Period: "2026-12", GrossMinor: 9900}},
		PaceChanges: []orderPaceChange{{
			ID: "c1", Addon: "pace-medium", AddonMinor: 150000, MonthlyMinor: 159900, NoticeRequired: true,
			EffectiveMonth: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), Accepted: now.AddDate(0, 0, -19),
		}},
	}
	for _, choice := range [][]string{nil, {endPaceID}} {
		review := quotePaceChange(o, "website", now, choice, true, true)
		if review.Pending == nil || review.Ending() != (choice != nil) {
			t.Fatalf("choice %v: review = %+v", choice, review)
		}
		if review.Ending() && review.Starts() != "2027-01" {
			t.Errorf("the ending starts %s, want 2027-01", review.Starts())
		}
		if got := review.EarliestLabel("en"); got != "February 2027" {
			t.Errorf("choice %v: the purchase starts %q at the earliest, want February 2027", choice, got)
		}
	}
}

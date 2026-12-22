package identity

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// catalogueStart records the catalogue prices the fixture's quote started from.
func catalogueStart(t *testing.T, oneTime, monthly int64) {
	t.Helper()
	if _, err := migrationDB(t).Exec(t.Context(), `UPDATE portal_proposals SET catalogue_price_key=$1,catalogue_one_time_minor=$2,catalogue_monthly_minor=$3`,
		strings.Repeat("a", 64), oneTime, monthly); err != nil {
		t.Fatal(err)
	}
}

func TestAgreedDiscountLines(t *testing.T) {
	for _, c := range []struct{ list, price int64 }{{0, 10000}, {30000, 30000}, {30000, 31000}, {0, 0}} {
		if agreedDiscount(c.list, c.price) != nil {
			t.Errorf("a price of %d from %d was called a discount", c.price, c.list)
		}
	}
	agreed := agreedDiscount(600000, 400000)
	launch := &launchPlace{Percent: 25, ListMinor: 400000, DiscountMinor: 100000}
	for _, c := range []struct {
		lang   string
		launch *launchPlace
		want   string
	}{
		{"da", nil, "Website — normalpris 6000 DKK, rabat −2000 DKK"},
		{"en", nil, "Website — list price 6000 DKK, discount −2000 DKK"},
		{"da", launch, "Website — normalpris 6000 DKK, rabat −2000 DKK, lanceringsrabat 25 % −1000 DKK"},
		{"en", launch, "Website — list price 6000 DKK, discount −2000 DKK, 25% launch discount −1000 DKK"},
	} {
		if got := discountLine("Website", c.lang, agreed, c.launch); got != c.want {
			t.Errorf("line=%q, want %q", got, c.want)
		}
	}
	if got := discountLine(strings.Repeat("ø", 200), "da", agreed, launch); utf8.RuneCountInString(got) != 200 || !utf8.ValidString(got) || !strings.HasSuffix(got, "−1000 DKK") {
		t.Fatal("a long line lost its discount or grew past 200 characters:", got)
	}
	monthly := periodDiscountLine(strings.Repeat("ø", 200), " — 2027-01", "da", agreedDiscount(30000, 10000), nil)
	if utf8.RuneCountInString(monthly) != 200 || !strings.HasSuffix(monthly, " — 2027-01 — normalpris 300 DKK, rabat −200 DKK") {
		t.Fatal("a long monthly line lost its period or its discount:", monthly)
	}
	if got := periodDiscountLine("Website", " — 2027-01", "da", nil, nil); got != "Website — 2027-01" {
		t.Fatalf("line=%q", got)
	}
}

// TestCardAgreedDiscountFromQuoteToPayment follows a waived one-time price and
// a reduced monthly price: the customer sees both before and after ordering,
// and Stripe gets only the subscription, at the agreed price.
func TestCardAgreedDiscountFromQuoteToPayment(t *testing.T) {
	b, fake := cardOrderFixture(t, 0, 10000)
	catalogueStart(t, 600000, 30000)
	withLaunch(t, 50)
	notes := map[string][]string{
		"da": {"Normalpris 6000 DKK, rabat −6000 DKK", "Normalpris 300 DKK, rabat −200 DKK"},
		"en": {"Normal price 6000 DKK, discount −6000 DKK", "Normal price 300 DKK, discount −200 DKK"},
	}
	for lang, want := range notes {
		body := receipt(t, b, lang)
		_, summary, _ := strings.Cut(body, `id="order-boundary"`)
		for _, note := range want {
			if !strings.Contains(summary, note) {
				t.Errorf("the %s order summary lacks %q", lang, note)
			}
		}
		if strings.Contains(body, `name="launch" value="yes"`) {
			t.Error("a waived one-time price also took a launch place")
		}
	}
	placeCardOrder(t, b)
	sessions := fake.sessions()
	if len(sessions) != 1 {
		t.Fatalf("checkout sessions=%d, want only the subscription", len(sessions))
	}
	if s := sessions[0]; s.Get("mode") != "subscription" || s.Get("line_items[0][price_data][unit_amount]") != "10000" ||
		!strings.HasSuffix(s.Get("line_items[0][price_data][product_data][name]"), " — list price 300 DKK, discount −200 DKK") {
		t.Fatalf("subscription line: %v", s)
	}
	for lang, want := range notes {
		body := receipt(t, b, lang)
		for _, note := range want {
			if !strings.Contains(body, note) {
				t.Errorf("the %s order receipt lacks %q", lang, note)
			}
		}
	}
	var mail string
	if err := b.pool.QueryRow(t.Context(), `SELECT body FROM portal_mail_outbox`).Scan(&mail); err != nil ||
		!strings.Contains(mail, "One-time price: 0 DKK (list price 6000 DKK, discount −6000 DKK)") ||
		!strings.Contains(mail, "Monthly price: 100 DKK (list price 300 DKK, discount −200 DKK)") {
		t.Fatal("the order confirmation does not name both discounts", err)
	}
}

// TestInvoiceAgreedDiscountStaysApartFromTheLaunchDiscount quotes below the
// catalogue price and then takes the launch discount off that quote.
func TestInvoiceAgreedDiscountStaysApartFromTheLaunchDiscount(t *testing.T) {
	b := billingFixture(t)
	catalogueStart(t, 400000, 12900)
	withLaunch(t, 50)
	fake, cfg := newFakeNumina(t)
	f, body := launchOrderForm(t, b, "da", "invoice")
	if !strings.Contains(body, "Normalpris 4000 DKK, rabat −1005 DKK") || !strings.Contains(body, "Lanceringsrabat</dt><dd>−749 DKK (25 %)") || !strings.Contains(body, "Normalpris 129 DKK, rabat −30 DKK") {
		t.Fatal("the order form does not show each discount")
	}
	if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/orders", f, b.site.URL); status != 303 {
		t.Fatalf("order=%d", status)
	}
	var mail string
	if err := b.pool.QueryRow(t.Context(), `SELECT body FROM portal_mail_outbox`).Scan(&mail); err != nil || !strings.Contains(mail, "Engangspris: 2246 DKK (normalpris 4000 DKK, rabat −1005 DKK, lanceringsrabat 25 % −749 DKK)") {
		t.Fatal("the order confirmation does not name each discount", err)
	}
	for _, inv := range acceptanceInvoice(t, b, fake, cfg) {
		if len(inv.Items) != 1 || inv.Items[0].UnitPrice != "1796.80" || !strings.HasSuffix(inv.Items[0].Description, " — normalpris 4000 DKK, rabat −1005 DKK, lanceringsrabat 25 % −749 DKK") {
			t.Fatalf("invoice line: %+v", inv.Items)
		}
	}
}

func TestSharedProposalShowsTheAgreedDiscount(t *testing.T) {
	b := acceptanceFixture(t)
	catalogueStart(t, 400000, 12900)
	for lang, want := range map[string]string{"da": "Normalpris 4000 DKK, rabat −1005 DKK", "en": "Normal price 4000 DKK, discount −1005 DKK"} {
		if !strings.Contains(receipt(t, b, lang), `<dd class="offer-price-note">`+want+`</dd>`) {
			t.Errorf("the shared %s offer lacks %q", lang, want)
		}
	}
}

// TestFullMonthlyDiscountIsShownWithoutAMonthlyCharge waives the monthly price
// and keeps the one-time price.
func TestFullMonthlyDiscountIsShownWithoutAMonthlyCharge(t *testing.T) {
	b, fake := cardOrderFixture(t, 10000, 0)
	catalogueStart(t, 10000, 30000)
	for lang, want := range map[string]string{"da": "Normalpris 300 DKK, rabat −300 DKK", "en": "Normal price 300 DKK, discount −300 DKK"} {
		_, summary, _ := strings.Cut(receipt(t, b, lang), `id="order-boundary"`)
		if !strings.Contains(summary, want) || strings.Contains(summary, "data-monthly-term") {
			t.Errorf("the %s order summary hides the waived monthly price or implies a charge", lang)
		}
	}
	placeCardOrder(t, b)
	if sessions := fake.sessions(); len(sessions) != 1 || sessions[0].Get("mode") != "payment" {
		t.Fatalf("checkout sessions: %v", sessions)
	}
	var mail string
	if err := b.pool.QueryRow(t.Context(), `SELECT body FROM portal_mail_outbox`).Scan(&mail); err != nil ||
		!strings.Contains(mail, "Monthly price: 0 DKK (list price 300 DKK, discount −300 DKK)") || strings.Contains(mail, "in advance on the 1st") {
		t.Fatal("the order confirmation hides the waived monthly price or implies a charge:", err, mail)
	}
}

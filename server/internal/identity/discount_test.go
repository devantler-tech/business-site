package identity

// cspell:words bestillingssiden

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/devantler-tech/business-site/server/internal/booking"
	"github.com/jackc/pgx/v5"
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
		{"da", launch, "Website — normalpris 6000 DKK, rabat −2000 DKK, introduktionsrabat 25 % −1000 DKK"},
		{"en", launch, "Website — list price 6000 DKK, discount −2000 DKK, 25% introductory discount −1000 DKK"},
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
		"da": {"Normalpris 6.000 DKK, rabat −6.000 DKK", "Normalpris 300 DKK, rabat −200 DKK"},
		"en": {"Normal price 6,000 DKK, discount −6,000 DKK", "Normal price 300 DKK, discount −200 DKK"},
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
		!strings.Contains(mail, "One-time price: 0 DKK including VAT (list price 6,000 DKK, discount −6,000 DKK)") ||
		!strings.Contains(mail, "Monthly price: 100 DKK including VAT (list price 300 DKK, discount −200 DKK)") {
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
	if !strings.Contains(body, "Normalpris 4.000 DKK, rabat −1.005 DKK") || !strings.Contains(body, "Introduktionsrabat</dt><dd>−749 DKK (25 %)") || !strings.Contains(body, "Normalpris 129 DKK, rabat −30 DKK") {
		t.Fatal("the order form does not show each discount")
	}
	if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/orders", f, b.site.URL); status != 303 {
		t.Fatalf("order=%d", status)
	}
	var mail string
	if err := b.pool.QueryRow(t.Context(), `SELECT body FROM portal_mail_outbox`).Scan(&mail); err != nil || !strings.Contains(mail, "Engangspris: 2.246 DKK inkl. moms (normalpris 4.000 DKK, rabat −1.005 DKK, introduktionsrabat 25 % −749 DKK)") {
		t.Fatal("the order confirmation does not name each discount", err)
	}
	for _, inv := range acceptanceInvoice(t, b, fake, cfg) {
		if len(inv.Items) != 1 || inv.Items[0].UnitPrice != "1796.80" || !strings.HasSuffix(inv.Items[0].Description, " — normalpris 4000 DKK, rabat −1005 DKK, introduktionsrabat 25 % −749 DKK") {
			t.Fatalf("invoice line: %+v", inv.Items)
		}
	}
}

func TestSharedProposalShowsTheAgreedDiscount(t *testing.T) {
	b := acceptanceFixture(t)
	catalogueStart(t, 400000, 12900)
	for lang, want := range map[string]string{"da": "Normalpris 4.000 DKK, rabat −1.005 DKK", "en": "Normal price 4,000 DKK, discount −1,005 DKK"} {
		if !strings.Contains(receipt(t, b, lang), `<dd class="offer-price-note">`+want+`</dd>`) {
			t.Errorf("the shared %s offer lacks %q", lang, want)
		}
	}
	for lang, want := range map[string]string{"da": "Alle priser i tilbuddet er inkl. moms.", "en": "All prices in this proposal include VAT."} {
		if !strings.Contains(receipt(t, b, lang), `<p id="offer-vat-note">`+want+`</p>`) {
			t.Errorf("the shared %s offer does not say that its prices include VAT", lang)
		}
	}
}

// TestOfferNoteAnnouncesPricesWithoutVAT keeps the offer from promising an EU
// company an order page that cannot show whole prices without VAT.
func TestOfferNoteAnnouncesPricesWithoutVAT(t *testing.T) {
	company := saleVAT{Treatment: vatEUReverse, Country: "DE", Number: "DE123456789"}
	whole, uneven := projectProposal{OneTimeMinor: 375000}, projectProposal{OneTimeMinor: 299900}
	discounted := projectProposal{OneTimeMinor: 299500}
	wholeDiscount, unevenDiscount := &launchPlace{ListMinor: 600000, DiscountMinor: 150000}, &launchPlace{ListMinor: 299500, DiscountMinor: 74900}
	for lang, want := range map[string]string{"da": "på bestillingssiden er priserne uden moms", "en": "the prices on the order page are without VAT"} {
		if !strings.Contains(company.offerNote(lang, whole, nil), want) || !strings.Contains(company.offerNote(lang, whole, wholeDiscount), want) {
			t.Errorf("the %s offer does not announce the price without VAT", lang)
		}
		if strings.Contains(company.offerNote(lang, uneven, nil), want) || strings.Contains(company.offerNote(lang, discounted, unevenDiscount), want) {
			t.Errorf("the %s offer promises a price without VAT that cannot be ordered", lang)
		}
		if strings.Contains(saleVAT{Treatment: vatEUPrivate, Country: "DE"}.offerNote(lang, whole, nil), want) {
			t.Errorf("the %s offer promises a private customer a price without VAT", lang)
		}
	}
}

// TestAgreedDiscountNeedsTheCatalogueService keeps a quote for something else,
// or one without hosting, from claiming a discount on the catalogue product.
func TestAgreedDiscountNeedsTheCatalogueService(t *testing.T) {
	quote := projectProposal{CatalogueOneTimeMinor: 600000, CatalogueMonthlyMinor: 30000, MonthlyMinor: 10000}
	if quote.OneTimeDiscount() == nil || quote.MonthlyDiscount() == nil {
		t.Fatal("a waived one-time price or a reduced monthly price lost its discount")
	}
	quote.MonthlyMinor = 0
	if quote.MonthlyDiscount() != nil {
		t.Fatal("a quote without hosting claims a hosting discount")
	}
	quote.MonthlyMinor, quote.Service.Kind = 10000, proposalServiceAppointment
	if quote.OneTimeDiscount() != nil || quote.MonthlyDiscount() != nil {
		t.Fatal("a consultation is shown as a discounted catalogue product")
	}
}

// TestConsultationOrderNamesNoCatalogueDiscount orders a consultation from a
// request that started from a website's catalogue price. Neither the receipt,
// the invoice nor the card payment may compare the two prices.
func TestConsultationOrderNamesNoCatalogueDiscount(t *testing.T) {
	for _, collection := range []string{"invoice", "card"} {
		t.Run(collection, func(t *testing.T) {
			b := acceptedAppointmentQuoteFixture(t)
			fake := cardBillingFixture(t, b)
			flags := append(acceptanceFlagNames(), "portal-invoice-billing", "portal-card-billing", "portal-paid-appointments")
			setFixturePortalFlags(t, b, flags, []any{true, true, true, true, true, true, true, true, true})
			const client = "private-client-key"
			if collection == "card" {
				linkFixtureBillingContact(t, b, client)
			}
			seedAppointmentWorkspaces(t, b.pool, client)
			catalogueStart(t, 90000000, 30000)
			ctx := t.Context()
			ref := appointmentQuoteRef{Request: proposalRequestID}
			var acceptance string
			if err := b.pool.QueryRow(ctx, `SELECT id,proposal_version,content_hash FROM portal_proposal_acceptances WHERE request_id=$1`, proposalRequestID).
				Scan(&acceptance, &ref.Version, &ref.Hash); err != nil {
				t.Fatal(err)
			}
			start, policy := appointmentHoldFixture(t)
			slot := appointmentOrderSelection{Reservation: secret(), Revision: 1}
			if err := pgx.BeginFunc(ctx, b.pool, func(tx pgx.Tx) error {
				_, err := policy.append(ctx, tx, slot.Reservation, client, 0, booking.Interval{Start: start, End: start.Add(30 * time.Minute)}, ref)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			_, hash := b.svc.termsFor("en", false)
			order, err := b.svc.placeOrder(ctx, authenticateExistingMember(t, b, "consent-client"), proposalRequestID, acceptance, collection, true, false, false, nil, mailContext{Lang: "en", TermsHash: hash, TermsAccepted: true}, slot)
			if err != nil {
				t.Fatal("the consultation could not be ordered", err)
			}
			if order.OneTimeDiscount != nil {
				t.Error("the receipt compares the consultation with the catalogue price")
			}
			if collection == "card" {
				if err := b.svc.ensureCheckouts(ctx, order.ID, b.site.URL, "en"); err != nil {
					t.Fatal(err)
				}
				sessions := fake.sessions()
				if len(sessions) != 1 || strings.Contains(sessions[0].Get("line_items[0][price_data][product_data][name]"), " DKK") {
					t.Errorf("the payment compares the consultation with the catalogue price: %v", sessions)
				}
				return
			}
			numina, cfg := newFakeNumina(t)
			for _, invoice := range acceptanceInvoice(t, b, numina, cfg) {
				if len(invoice.Items) != 1 || strings.Contains(invoice.Items[0].Description, " DKK") {
					t.Errorf("the invoice compares the consultation with the catalogue price: %+v", invoice.Items)
				}
			}
		})
	}
}

// TestQuoteWithoutHostingShowsNoMonthlyDiscount checks the order form and the
// stored confirmation.
func TestQuoteWithoutHostingShowsNoMonthlyDiscount(t *testing.T) {
	b, _ := cardOrderFixture(t, 10000, 0)
	catalogueStart(t, 10000, 30000)
	for _, lang := range []string{"da", "en"} {
		if body := receipt(t, b, lang); strings.Contains(body, "300 DKK") {
			t.Errorf("the %s order form claims a hosting discount", lang)
		}
	}
	placeCardOrder(t, b)
	var mail string
	if err := b.pool.QueryRow(t.Context(), `SELECT body FROM portal_mail_outbox`).Scan(&mail); err != nil || strings.Contains(mail, "300 DKK") {
		t.Fatal("the order confirmation claims a hosting discount", err)
	}
}

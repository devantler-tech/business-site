package identity

import (
	"errors"
	"html"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// Save the new address through the customer's own form. The EU sales switch
// can be closed again before the customer returns to their existing order.
func movePaceCustomer(t *testing.T, b *browserFixture, country string) {
	t.Helper()
	if country == countryOther {
		mustSaveBilling(t, b, outsideEUOnly)
		return
	}
	card := b.svc.cardBilling() != nil
	if !card {
		cardBillingFixture(t, b)
	}
	if err := b.svc.EnableEUSales(&fixtureVATRegister{}); err != nil {
		t.Fatal(err)
	}
	euFlags(t, b, true)
	mustSaveBilling(t, b, germanPrivate)
	setPacePurchaseFixture(t, b, card, true)
}

// cspell:words fakturaoplysninger
func checkStalePaceForm(t *testing.T, b *browserFixture, lang string, fields url.Values) {
	t.Helper()
	status, body, _ := b.request(http.MethodPost, invoicePacePath+"/pace-change", fields, b.site.URL)
	notice, link := "Your order has not changed", "Check billing details"
	if lang == "da" {
		notice, link = "Din ordre er ikke ændret", "Kontrollér fakturaoplysninger"
	}
	if status != http.StatusConflict || !strings.Contains(body, notice) {
		t.Errorf("%s stale form returned %d without the billing refusal", lang, status)
		return
	}
	if checkoutContactLink(t, body, link) != "/portal/contact?checkout="+proposalRequestID+"&from=pace&lang="+lang ||
		strings.Contains(body, "/pace-change?") || strings.Contains(body, "#pace-terms-accepted") || strings.Contains(body, "#pace-early-start") {
		t.Errorf("%s refusal lost the request or links to an unavailable action", lang)
	}
}

func TestPaceBillingCorrectionReturnsToTheExistingOrder(t *testing.T) {
	b, _, _, _ := openCardPaceFixture(t)
	fields := paceInvoiceForm(t, b, "pace-slow")
	mustSaveBilling(t, b, outsideEUOnly)
	status, refusal, _ := b.request(http.MethodPost, invoicePacePath+"/pace-change", fields, b.site.URL)
	if status != http.StatusConflict {
		t.Fatal("expected a stale Pace review", status)
	}
	contact := checkoutContactLink(t, refusal, "Check billing details")
	en := mustPage(t, b, contact)
	da := checkoutContactLink(t, en, "Dansk")
	page := mustPage(t, b, da)
	back := checkoutContactLink(t, page, "Tilbage til forespørgslen")
	if back != invoicePacePath+"?lang=da#order-payment" || !strings.Contains(page, `action="`+html.EscapeString(da)+`"`) {
		t.Fatal("switching language lost the link to the current order")
	}
	form := workNativeForm(t, page, `contact\?[^"]+`)
	form.Set("email", "client@example.invalid")
	form.Set("country", "DK")
	form.Set("street", "Example Street 1")
	form.Set("zip", "1234")
	form.Set("city", "Example City")
	// A CVR number without a company name is invalid. The correction must
	// keep the link to the same order, including after switching languages.
	form.Set("cvr", "12345678")
	status, invalid, _ := b.request(http.MethodPost, da, form, b.site.URL)
	if status != http.StatusBadRequest || checkoutContactLink(t, invalid, "Tilbage til forespørgslen") != back {
		t.Fatal("invalid billing details lost the return path", status)
	}
	form = workNativeForm(t, invalid, `contact\?[^"]+`)
	form.Set("email", "client@example.invalid")
	form.Set("cvr", "")
	status, _, headers := b.request(http.MethodPost, da, form, b.site.URL)
	if status != http.StatusSeeOther || headers.Get("Location") != back {
		t.Fatal("billing correction did not return to the same order", status)
	}
	order := mustPage(t, b, back)
	if !strings.Contains(order, `id="order-payment"`) || !strings.Contains(order, `id="pace-plan"`) || strings.Contains(order, `name="pace_review"`) {
		t.Fatal("the customer must be able to choose a fresh plan from the order")
	}
	checkPacePurchaseRows(t, b, fields.Get("order"), 0)
}

func forEachPaceMove(t *testing.T, run func(*testing.T, string, string)) {
	t.Helper()
	for _, path := range []string{"invoice", "card"} {
		for _, country := range []string{"DE", countryOther} {
			t.Run(path+"/"+country, func(t *testing.T) {
				run(t, path, country)
			})
		}
	}
}

func TestPacePurchaseRechecksBillingCountry(t *testing.T) {
	forEachPaceMove(t, func(t *testing.T, path, country string) {
		var b *browserFixture
		pace := "pace-medium"
		if path == "invoice" {
			b, _ = invoicePaceFixture(t)
			linkFixtureBillingContact(t, b, "private-client-key")
		} else {
			b, _, _, _ = openCardPaceFixture(t)
			pace = "pace-slow"
		}
		// Both forms were opened while the order and address agreed.
		forms := map[string]url.Values{}
		for _, lang := range []string{"da", "en"} {
			page := mustPage(t, b, invoicePacePath+"?lang="+lang+"&pace="+pace)
			forms[lang] = workNativeForm(t, page, "pace-change")
		}
		movePaceCustomer(t, b, country)
		check := func(t *testing.T) {
			t.Helper()
			for lang, fields := range forms {
				page := mustPage(t, b, invoicePacePath+"?lang="+lang+"&pace="+pace)
				if strings.Contains(page, `id="pace-plan"`) || strings.Contains(page, `name="pace_review"`) {
					t.Errorf("%s still offers a new Pace plan", lang)
				}
				for _, field := range []string{"terms_accepted", "early_start"} {
					if fields.Get(field) != "yes" {
						t.Fatalf("missing fixture consent %s", field)
					}
					fields.Del(field)
					checkStalePaceForm(t, b, lang, fields)
					fields.Set(field, "yes")
				}
				checkStalePaceForm(t, b, lang, fields)
			}
		}
		t.Run("moved", check)
		mustSaveBilling(t, b, url.Values{"country": {""}, "cvr": {""}, "street": {""}, "zip": {""}, "city": {""}})
		t.Run("cleared", check)
		checkPacePurchaseRows(t, b, forms["en"].Get("order"), 0)
		mustSaveBilling(t, b, nil)
		submitPaceChange(t, b, paceInvoiceForm(t, b, pace))
		// Replaying a recorded purchase after another move needs no new consent.
		movePaceCustomer(t, b, countryOther)
		forms["en"].Del("early_start")
		forms["en"].Del("terms_accepted")
		submitPaceChange(t, b, forms["en"])
	})
}

func checkPacePurchaseRows(t *testing.T, b *browserFixture, order string, want int) {
	t.Helper()
	var agreements, intents int
	if err := b.pool.QueryRow(t.Context(), `SELECT
 (SELECT count(*) FROM portal_pace_agreements WHERE order_id=$1),
 (SELECT count(*) FROM portal_card_pace_intents WHERE order_id=$1)`,
		order).Scan(&agreements, &intents); err != nil || agreements != want || intents != want {
		t.Fatalf("got %d agreements and %d card intents, want %d each: %v", agreements, intents, want, err)
	}
}

func TestPacePurchaseLocksBillingCountry(t *testing.T) {
	b, recorder, _, _ := openCardPaceFixture(t)
	fields := paceInvoiceForm(t, b, "pace-slow")
	var lookups atomic.Int32
	recorder.afterPrice = func() {
		lookups.Add(1)
		// A second connection must be unable to edit the address between
		// the country check and the agreement being recorded.
		_, err := b.pool.Exec(t.Context(), `SELECT 1 FROM portal_contacts
 WHERE client_id='private-client-key' FOR NO KEY UPDATE NOWAIT`)
		var busy *pgconn.PgError
		if !errors.As(err, &busy) || busy.Code != "55P03" {
			t.Errorf("billing contact was not locked during purchase: %v", err)
		}
	}
	submitPaceChange(t, b, fields)
	mustSaveBilling(t, b, outsideEUOnly)
	submitPaceChange(t, b, fields)
	if got := lookups.Load(); got != 1 {
		t.Fatalf("got %d price lookups for one purchase and its replay, want 1", got)
	}
	checkPacePurchaseRows(t, b, fields.Get("order"), 1)
}

// An older order can predate the country field. Only a billing contact
// linked to this workspace can stand in for that missing value.
func TestPacePurchaseWithNoSavedCountry(t *testing.T) {
	b, _ := invoicePaceFixture(t)
	fields := paceInvoiceForm(t, b, "pace-medium")
	fixtureExec(t, b.pool, `UPDATE portal_contacts SET billing_country='',street='',zip='',city=''`)
	fixtureExec(t, b.pool, `INSERT INTO portal_numina_contacts(client_id,contact_id) VALUES('other-workspace','other-contact')`)
	if page := mustPage(t, b, invoicePacePath+"?lang=en"); strings.Contains(page, `id="pace-plan"`) {
		t.Fatal("a link in another workspace unlocked a Pace purchase")
	}
	if status, _, _ := b.request(http.MethodPost, invoicePacePath+"/pace-change", fields, b.site.URL); status != http.StatusConflict {
		t.Fatalf("Pace without a saved country or billing link returned %d", status)
	}
	linkFixtureBillingContact(t, b, "private-client-key")
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-medium"))
}

func TestPaceEndingAfterBillingCountryChange(t *testing.T) {
	forEachPaceMove(t, func(t *testing.T, path, country string) {
		var b *browserFixture
		if path == "invoice" {
			b, _ = invoicePaceFixture(t)
		} else {
			var clock *time.Time
			var renewal time.Time
			var order string
			b, _, clock, renewal, order = startedCardPaceFixture(t)
			payFixtureMonth(t, b, clock, order, renewal, 62500)
		}
		movePaceCustomer(t, b, country)
		for _, lang := range []string{"en", "da"} {
			page := mustPage(t, b, invoicePacePath+"?lang="+lang)
			if !strings.Contains(page, "pace=pace-none#pace-review") || strings.Contains(page, `id="pace-plan"`) {
				t.Errorf("%s should offer only the option to end Pace", lang)
			}
		}
		submitPaceChange(t, b, paceInvoiceForm(t, b, endPaceID))
		var ends int
		if err := b.pool.QueryRow(t.Context(), "SELECT count(*) FROM portal_pace_agreements WHERE addon_id=$1", endPaceID).Scan(&ends); err != nil || ends != 1 {
			t.Errorf("end agreements=%d, %v", ends, err)
		}
	})
}

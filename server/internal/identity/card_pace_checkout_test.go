package identity

// cspell:words færdigt

import (
	"net/http"
	"strings"
	"testing"
)

func TestCardPaceCheckoutRequiresCardPace(t *testing.T) {
	b, stripe := cardOrderFixture(t, 0, 12500)
	setPacePurchaseFixture(t, b, true, true)
	query := "lang=en&pace=pace-slow&addon=statistics"
	form := workNativeForm(t, orderPageText(t, b, query), "orders")
	form.Set("collection", "card")

	cardFlags(t, b, true)
	mixed := orderPageText(t, b, query)
	if strings.Contains(mixed, `name="collection" value="card"`) || !strings.Contains(mixed, `name="collection" value="invoice"`) || !strings.Contains(mixed, "pace_early_start") {
		t.Error("only invoice payment should be available with Pace")
	}
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-card-billing"),
		[]any{true, true, true, true, true, true, false, true})
	for _, suffix := range []string{"", "&edit-addons=1"} {
		page := orderPageText(t, b, query+suffix)
		if strings.Contains(page, "pace-slow") || strings.Contains(page, "pace_early_start") || !strings.Contains(page, "statistics") {
			t.Error("the card-only checkout should keep statistics and leave out Pace")
		}
	}
	if status, _, _ := b.request(http.MethodPost, invoicePacePath+"/orders", form, b.site.URL); status != http.StatusForbidden {
		t.Errorf("a card order reviewed before the pause returned %d", status)
	}
	noOrders(t, b)
	if len(stripe.sessions()) != 0 {
		t.Fatal("the refused order started payment")
	}
}

func TestCardPaceActiveMonthlyAmount(t *testing.T) {
	b, _, clock, renewal, order := startedCardPaceFixture(t)
	check := func(want string) {
		t.Helper()
		for lang, label := range map[string]string{"en": "Monthly amount", "da": "Månedsbeløb"} {
			page := orderPageText(t, b, "lang="+lang)
			if !strings.Contains(page, `id="checkout-amount-monthly">`+label+" · "+want+" DKK</strong>") {
				t.Errorf("%s: the active monthly card payment should show %s DKK", lang, want)
			}
		}
	}
	check("125")
	payFixtureMonth(t, b, clock, order, renewal, 62500)
	check("625")
}

func TestCardFinalMonthKeepsPaidPaceAmount(t *testing.T) {
	b, _, clock, renewal, order := startedCardPaceFixture(t)
	payFixtureMonth(t, b, clock, order, renewal, 62500)
	form := clientEndForm(t, b, "en", renewal.Format("2006-01"))
	if code, _, _ := b.request(http.MethodPost, clientEndPath, form, b.site.URL); code != http.StatusSeeOther {
		t.Fatalf("ending hosting returned %d", code)
	}
	for lang, label := range map[string]string{"en": "Monthly amount", "da": "Månedsbeløb"} {
		page := orderPageText(t, b, "lang="+lang)
		if !strings.Contains(page, `id="checkout-amount-monthly">`+label+" · 625 DKK</strong>") {
			t.Errorf("%s: ending hosting lost the 625 DKK paid for the final month", lang)
		}
	}
}

func TestCheckoutCardPaceStart(t *testing.T) {
	for lang, exception := range map[string]string{
		"en": "If you pay by card, Pace starts one month later if the project is marked complete in the month you order it or just before the 1st.",
		"da": "Betaler du med kort, begynder Pace en måned senere, hvis projektet bliver markeret som færdigt i den måned, du bestiller det, eller lige før den 1.",
	} {
		t.Run(lang, func(t *testing.T) {
			b, _ := cardOrderFixture(t, 0, 12500)
			setPacePurchaseFixture(t, b, true, true)
			page := orderPageText(t, b, "lang="+lang+"&pace=pace-slow")
			if !strings.Contains(page, exception) {
				t.Error("the order review omits the later card start")
			}
			consent := map[string]string{"en": "to start as described above,", "da": "begynder som beskrevet ovenfor,"}
			if !strings.Contains(page, consent[lang]) {
				t.Error("the early start consent should refer to the rule above it")
			}
			form := workNativeForm(t, page, "orders")
			form.Set("collection", "card")
			form.Del("pace_early_start")
			if status, refusal, _ := b.request(http.MethodPost, invoicePacePath+"/orders", form, b.site.URL); status != http.StatusConflict || !strings.Contains(refusal, exception) {
				t.Errorf("the missing consent response omits the later card start (%d)", status)
			}
			form.Set("pace_early_start", "yes")
			if status, _, _ := b.request(http.MethodPost, invoicePacePath+"/orders", form, b.site.URL); status != http.StatusSeeOther {
				t.Fatalf("card checkout returned %d", status)
			}
			var body string
			if err := b.pool.QueryRow(t.Context(), `SELECT body FROM portal_mail_outbox WHERE kind='order-confirmation'`).Scan(&body); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(body, exception) || !strings.Contains(orderPageText(t, b, "lang="+lang), exception) {
				t.Error("the confirmation or the receipt omits the later card start")
			}
			cardFlags(t, b, true)
			if status, _, _ := b.request(http.MethodPost, invoicePacePath+"/orders", form, b.site.URL); status != http.StatusSeeOther {
				t.Errorf("retrying the recorded order after a pause returned %d", status)
			}
		})
	}
}

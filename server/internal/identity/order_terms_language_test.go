package identity

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestEnglishOrderShowsAndCopiesBothTerms(t *testing.T) {
	b := billingFixture(t)
	path := "/portal/requests/" + proposalRequestID
	stale, page := orderFormFields(t, b, "en")
	beforeOrder, _, found := strings.Cut(page, `id="order-boundary"`)
	_, danishDetails, marked := strings.Cut(beforeOrder, `<details class="order-terms" lang="da">`)
	danishDetails, _, _ = strings.Cut(danishDetails, "</details>")
	if !found || !strings.Contains(beforeOrder, fixtureTermsEN) ||
		!marked || !strings.Contains(danishDetails, fixtureTermsDA) || !strings.Contains(danishDetails, danishTermsNote) {
		t.Error("English checkout did not show both terms, mark the Danish text and say why it is there")
	}

	newDanish := fixtureTermsDA + "\n\nVersion 2"
	if err := b.svc.LinkOrderTerms(checkoutFixtureTerms(fixtureTermsEN, newDanish, false)); err != nil {
		t.Fatal(err)
	}
	stale.Set("collection", "invoice")
	if status, _, _ := b.request(http.MethodPost, path+"/orders", stale, b.site.URL); status != http.StatusConflict {
		t.Fatalf("the old order form survived a change to the Danish terms: %d", status)
	}

	form := orderForm(t, b, "en")
	if status, _, _ := b.request(http.MethodPost, path+"/orders", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("order with the current terms was refused: %d", status)
	}
	mail := deliverFixtureMail(t, b, &fakeMailer{})
	if len(mail) != 1 || !strings.Contains(mail[0].Body, fixtureTermsEN) || !strings.Contains(mail[0].Body, newDanish) {
		t.Fatal("the original English confirmation did not include both documents")
	}
	if !strings.Contains(mail[0].Body, "This is the Danish version of the terms and withdrawal form above, for your records.\n\n"+newDanish) {
		t.Error("the English confirmation does not say why it contains Danish terms")
	}
	var hash string
	if err := b.pool.QueryRow(t.Context(), `SELECT terms_sha256 FROM portal_mail_outbox WHERE kind='order-confirmation'`).Scan(&hash); err != nil || hash != form.Get("terms_hash") {
		t.Fatalf("the confirmation did not retain the exact terms reference: %v", err)
	}

	if err := b.svc.LinkOrderTerms(checkoutFixtureTerms("A later English copy", "A later Danish copy", false)); err != nil {
		t.Fatal(err)
	}
	if status, _, _ := b.request(http.MethodPost, path+"/orders", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the original order could not be retried after a publication: %d", status)
	}
	if status, body, _ := b.request(http.MethodGet, path+"/agreement?lang=da", nil, ""); status != http.StatusOK || body != mail[0].Body {
		t.Fatalf("the original confirmation changed after publication: %d", status)
	}
}

func TestDanishOrderShowsAndCopiesItsDanishTerms(t *testing.T) {
	b := billingFixture(t)
	path := "/portal/requests/" + proposalRequestID
	form, page := orderFormFields(t, b, "da")
	if !strings.Contains(page, fixtureTermsDA) || strings.Contains(page, fixtureTermsEN) {
		t.Fatal("Danish checkout did not show its Danish terms")
	}
	form.Set("collection", "invoice")
	if status, _, _ := b.request(http.MethodPost, path+"/orders", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("Danish order refused: %d", status)
	}
	if status, body, _ := b.request(http.MethodGet, path+"/agreement?lang=en", nil, ""); status != http.StatusOK ||
		!strings.Contains(body, fixtureTermsDA) || strings.Contains(body, fixtureTermsEN) || strings.Contains(body, "Danish version") {
		t.Fatalf("Danish original did not preserve its document: %d", status)
	}
}

func TestBilingualOrderConfirmationFitsWithinItsBound(t *testing.T) {
	b := billingFixture(t)
	path := "/portal/requests/" + proposalRequestID
	t.Run("oversized confirmation rolls back", func(t *testing.T) {
		// Bypass document admission to exercise the full-body limit after the tentative order insert.
		oversized := checkoutFixtureTerms(strings.Repeat("a", orderConfirmationMaxRunes), fixtureTermsDA, false)
		b.svc.orderTerms.Store(&oversized)
		form := orderForm(t, b, "en")
		if status, _, _ := b.request(http.MethodPost, path+"/orders", form, b.site.URL); status != http.StatusServiceUnavailable {
			t.Fatalf("invoice order with oversized confirmation returned %d", status)
		}
		var count int
		if err := b.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_orders) +
 (SELECT count(*) FROM portal_mail_outbox)`).Scan(&count); err != nil || count != 0 {
			t.Fatalf("oversized confirmation left an order or outbox row: count=%d, err=%v", count, err)
		}
	})

	english := fixtureTermsEN + "\n\n" + strings.Repeat("English terms.\n", 1130)
	danish := fixtureTermsDA + "\n\n" + strings.Repeat("Danske vilkår.\n", 1130)
	if err := b.svc.LinkOrderTerms(checkoutFixtureTerms(english, danish, false)); err != nil {
		t.Fatal(err)
	}
	placeInvoiceOrder(t, b)
	status, body, _ := b.request(http.MethodGet, path+"/agreement", nil, "")
	if status != http.StatusOK || utf8.RuneCountInString(body) <= 32000 ||
		!strings.Contains(body, english) || !strings.Contains(body, danish) ||
		!strings.Contains(body, fixtureProcessingSchedule.English) {
		t.Fatalf("the download did not return the full hosted bilingual confirmation: %d", status)
	}
}

func TestOrderConfirmationBodyFits(t *testing.T) {
	const terms = "The accepted terms."
	const end = "\n"
	longTerms := strings.Repeat("English terms.\n", 1130) + "\n" + strings.Repeat("Danske vilkår.\n", 1130)
	for _, lang := range []string{"en", "da"} {
		t.Run(lang, func(t *testing.T) {
			var body strings.Builder
			data := orderMail{Collection: "invoice", TermsText: longTerms}
			if err := mailTemplates.ExecuteTemplate(&body, "order-confirmation-"+lang, data); err != nil {
				t.Fatal(err)
			}
			if !orderConfirmationBodyFits(body.String(), longTerms) {
				t.Fatal("confirmation refused the complete terms rendered by the mail template")
			}
		})
	}

	fullSizeTerms := strings.Repeat("å", 262143)
	for _, trial := range []struct {
		name, body, acceptedTerms string
		want                      bool
	}{
		{"details at limit", strings.Repeat("å", 31999) + terms + end, terms, true},
		{"details over limit", strings.Repeat("å", 32000) + terms + end, terms, false},
		{"complete body at limit", fullSizeTerms + end, fullSizeTerms, true},
		{"complete body over limit", "a" + fullSizeTerms + end, fullSizeTerms, false},
		{"missing terms", "Order details\n", "", false},
		{"changed terms", "Order details\n" + terms + end, "Other terms.", false},
	} {
		t.Run(trial.name, func(t *testing.T) {
			if got := orderConfirmationBodyFits(trial.body, trial.acceptedTerms); got != trial.want {
				t.Fatalf("confirmation fits = %v, want %v", got, trial.want)
			}
		})
	}
}

func TestOrderConfirmationSizeMigrationPreservesOriginal(t *testing.T) {
	b := billingFixture(t)
	path := "/portal/requests/" + proposalRequestID
	form := orderForm(t, b, "da")
	if status, _, _ := b.request(http.MethodPost, path+"/orders", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the existing Danish order was refused: %d", status)
	}
	status, original, _ := b.request(http.MethodGet, path+"/agreement", nil, "")
	if status != http.StatusOK || !strings.Contains(original, fixtureTermsDA) {
		t.Fatal("the legacy-sized receipt was unavailable before upgrade")
	}

	owner := migrationDB(t)
	rewindOrderConfirmationSizeFixture(t, owner)
	if err := Migrate(t.Context(), owner); err != nil {
		t.Fatal(err)
	}
	if status, body, _ := b.request(http.MethodGet, path+"/agreement", nil, ""); status != http.StatusOK || body != original {
		t.Fatalf("the migration changed a prior confirmation: %d", status)
	}
	_, err := b.pool.Exec(t.Context(), `INSERT INTO portal_mail_outbox(id,order_id,kind,recipient,subject,body)
 VALUES($1,$2,'withdrawal-receipt','client@example.invalid','Fictional receipt',repeat('x',20001))`, secret(), orderID(t, b))
	var refused *pgconn.PgError
	if !errors.As(err, &refused) || refused.Code != "23514" || refused.ConstraintName != "portal_mail_outbox_body_check" {
		t.Fatalf("the migration widened the withdrawal receipt bound: %v", err)
	}
}

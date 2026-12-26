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
	for _, trial := range []struct {
		name string
		size int
		want int
	}{{"fits", 10600, http.StatusSeeOther}, {"oversized", 17000, http.StatusServiceUnavailable}} {
		t.Run(trial.name, func(t *testing.T) {
			b := billingFixture(t)
			english := fixtureTermsEN + "\n\n" + strings.Repeat("English terms. ", trial.size/15)
			danish := fixtureTermsDA + "\n\n" + strings.Repeat("Danske vilkår. ", trial.size/15)
			if err := b.svc.LinkOrderTerms(checkoutFixtureTerms(english, danish, false)); err != nil {
				t.Fatal(err)
			}
			path := "/portal/requests/" + proposalRequestID
			form := orderForm(t, b, "en")
			if status, _, _ := b.request(http.MethodPost, path+"/orders", form, b.site.URL); status != trial.want {
				t.Fatalf("order status=%d, want %d", status, trial.want)
			}
			if trial.want == http.StatusSeeOther {
				status, body, _ := b.request(http.MethodGet, path+"/agreement", nil, "")
				if status != http.StatusOK || utf8.RuneCountInString(body) <= 20000 ||
					!strings.Contains(body, english) || !strings.Contains(body, danish) {
					t.Fatalf("the download did not return the full bilingual confirmation: %d", status)
				}
				return
			}
			var total int
			if err := b.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_orders) +
 (SELECT count(*) FROM portal_mail_outbox)`).Scan(&total); err != nil || total != 0 {
				t.Fatalf("an oversized confirmation changed the order store: %v", err)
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

package identity

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestOperatorEndsHostingOnlyAfterReview(t *testing.T) {
	b, _, _ := danishOrderFixture(t)
	operatorEndForm(t, b, "review-operator")
	base := progressOperatorPath + "?lang=en&end="
	choice := mustPage(t, b, base+"choose")
	if !strings.Contains(choice, "end=hosting") || !strings.Contains(choice, "end=request") || strings.Contains(choice, orderEndPath) {
		t.Fatal("ending options must not submit an ending")
	}
	for _, query := range []string{"hosting", "hosting&last_month=2000-01", "hosting&last_month=not-a-month"} {
		if page := mustPage(t, b, base+query); !strings.Contains(page, "order-last-month") || strings.Contains(page, orderEndPath) {
			t.Fatal("the end date must be checked before confirmation", query)
		}
	}
	last := firstOfNextMonth(time.Now())
	month := monthPeriod(last)
	review := mustPage(t, b, base+"hosting&last_month="+month)
	for _, want := range []string{"From " + renewalLabel(last.AddDate(0, 1, 0), "en"), "Existing invoices and payments still apply.",
		"30 days", "monthly add-ons", "Your monthly services are ending", "Keep hosting", endHostingLabel(last, "en"), `class="end-service"`, "end=hosting&amp;last_month=" + month,
		`type="checkbox" name="confirmation" value="` + month + `" required`} {
		if !strings.Contains(review, want) {
			t.Errorf("missing %q on the hosting review", want)
		}
	}
	if strings.Contains(review, "/finished") || strings.Contains(review, "/order-completion") {
		t.Fatal("another action appeared on the hosting confirmation")
	}
	form := workNativeForm(t, review, "order-end")
	for _, confirmation := range []string{"", monthPeriod(last.AddDate(0, 1, 0))} {
		form.Set("confirmation", confirmation)
		if status, _, _ := b.request("POST", orderEndPath, form, b.site.URL); status != http.StatusConflict {
			t.Fatalf("wrong confirmation returned %d", status)
		}
	}
	var recorded bool
	if err := b.pool.QueryRow(t.Context(), "SELECT EXISTS(SELECT 1 FROM portal_order_ends)").Scan(&recorded); err != nil || recorded {
		t.Fatalf("a GET or unconfirmed POST ended hosting: %v", err)
	}
	form.Set("confirmation", month)
	if status, _, _ := b.request("POST", orderEndPath, form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("confirmed notice returned %d", status)
	}
}

func TestDeliveryAndHostingStaySeparateUntilRenewal(t *testing.T) {
	b, _ := paidCollection(t)
	completeFixtureOrder(t)
	customer := b.client
	operator := triageSignIn(t, b, "delivery-operator", "operator-workspace", "operator")
	owner := migrationDB(t)
	next := firstOfNextMonth(time.Now())
	check := func(t *testing.T, runs bool) {
		t.Helper()
		for _, trial := range []struct{ lang, label, payment, code, deadline string }{
			{"en", "Delivered, hosting runs", "Next payment", "no download deadline", "Available to download until at least"},
			{"da", "Leveret, hosting kører", "Næste betaling", "ingen frist", "Koden kan hentes mindst indtil"},
		} {
			for path, session := range map[string]*http.Client{progressOperatorPath: operator, codeCustomerPath: customer} {
				b.client = session
				body := mustPage(t, b, path+"?lang="+trial.lang)
				for _, text := range []string{trial.label, trial.payment, renewalLabel(next, trial.lang), trial.code} {
					if strings.Contains(body, text) != runs {
						t.Errorf("%s (%s) running %t, unexpected presence or absence of %q", path, trial.lang, runs, text)
					}
				}
				if strings.Contains(body, trial.deadline) == runs || strings.Contains(body, "Project completed") || strings.Contains(body, "Projekt afsluttet") ||
					runs && (strings.Contains(body, "Code handover incomplete") || strings.Contains(body, "ikke færdig") || strings.Contains(body, "its hosting ended")) {
					t.Errorf("%s (%s) shows the wrong collection period or status for running %t", path, trial.lang, runs)
				}
			}
		}
	}
	t.Run("running-before-first-payment", func(t *testing.T) { check(t, true) })
	fixtureExec(t, owner, `INSERT INTO portal_order_ends(order_id,last_month,source,operator_issuer,operator_subject)
 SELECT id,$1,'operator','fixture','operator' FROM portal_orders`, next.AddDate(0, 1, 0))
	t.Run("ends-later", func(t *testing.T) { check(t, true) })
	fixtureExec(t, owner, `UPDATE portal_order_ends SET last_month=$1`, next.AddDate(0, -2, 0))
	t.Run("ended", func(t *testing.T) { check(t, false) })
}

func TestCustomerEndReviewsAreIndividualPages(t *testing.T) {
	b, _ := invoicePaceFixture(t)
	base := invoicePacePath + "?lang=en"
	receipt := mustPage(t, b, base)
	for selection, subject := range map[string]string{
		"end=hosting":    "Your monthly services are ending",
		"end=statistics": "Your monthly add-on is ending",
		"pace=pace-none": "Pace cancellation confirmation",
	} {
		page := mustPage(t, b, base+"&"+selection)
		if !strings.Contains(receipt, selection) || !strings.Contains(page, subject) ||
			strings.Count(page, `name="confirmation"`) != 1 || !strings.Contains(page, `type="checkbox" name="confirmation"`) ||
			strings.Contains(page, `id="pace-plan"`) {
			t.Errorf("%s does not have its own review and confirmation", selection)
		}
	}
}

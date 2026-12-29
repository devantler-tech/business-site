package identity

// cspell:words aftalt levering senest januar leveringsfristen overskredet

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestTheAgreedDeliveryDateIsShownUntilTheProjectIsDelivered orders a project with 21
// days of delivery time. An order after midnight in Denmark counts from the new day.
func TestTheAgreedDeliveryDateIsShownUntilTheProjectIsDelivered(t *testing.T) {
	b := orderFactsFixture(t, orderFactsCase{monthly: "99"})
	if status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/proposal-acceptance", acceptanceForm(t, b), b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("accepting the offer returned %d", status)
	}
	placeInvoiceOrder(t, b)
	customer := b.client
	operator := triageSignIn(t, b, "delivery-date-operator", "operator-workspace", "operator")
	setFixtureHandoffProgress(t, b, true)

	owner := migrationDB(t)
	placed := func(at time.Time) {
		t.Helper()
		fixtureExec(t, owner, `UPDATE portal_orders SET placed_at=$1`, at)
	}
	page := func(client *http.Client, path, lang string) string {
		t.Helper()
		b.client = client
		return mustPage(t, b, path+"?lang="+lang)
	}
	customerPath := "/portal/requests/" + proposalRequestID

	placed(time.Date(2099, time.December, 30, 23, 30, 0, 0, time.UTC))
	for _, sees := range []struct {
		client           *http.Client
		path, lang, want string
	}{
		{customer, customerPath, "en", "Agreed delivery: by 21 January 2100"},
		{customer, customerPath, "da", "Aftalt levering: senest 21. januar 2100"},
		{operator, progressOperatorPath, "da", "Aftalt levering: senest 21. januar 2100"},
	} {
		body := page(sees.client, sees.path, sees.lang)
		if !strings.Contains(body, sees.want) {
			t.Errorf("%s does not say %q", sees.path, sees.want)
		}
		if strings.Contains(body, "Leveringsfristen er overskredet") {
			t.Errorf("%s says that a later date has passed", sees.path)
		}
	}

	today := time.Now().In(copenhagen)
	for days, late := range map[int]bool{21: false, 22: true} {
		placed(time.Date(today.Year(), today.Month(), today.Day()-days, 12, 0, 0, 0, copenhagen))
		if got := strings.Contains(page(operator, progressOperatorPath, "da"), "Leveringsfristen er overskredet"); got != late {
			t.Errorf("%d days after the order the operator is told that the date has passed: %t", days, got)
		}
		if strings.Contains(page(customer, customerPath, "da"), "Leveringsfristen er overskredet") {
			t.Error("the customer sees the operator's reminder")
		}
	}

	b.client = operator
	seedProjectHandoffReady(t, owner)
	form := projectHandoffForm(t, b, progressOperatorPath, mustPage(t, b, progressOperatorPath+"?lang=en"))
	if status, _, _ := b.request(http.MethodPost, progressOperatorPath+"/handoff", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("recording the delivery returned %d", status)
	}
	for path, client := range map[string]*http.Client{customerPath: customer, progressOperatorPath: operator} {
		if body := page(client, path, "da"); strings.Contains(body, "Aftalt levering") || strings.Contains(body, "Leveringsfristen er overskredet") {
			t.Errorf("%s still shows the agreed date after the delivery", path)
		}
	}
}

// TestAnOrderWithoutADeliveryTimeShowsNoDate covers older offers and applications that
// already ran.
func TestAnOrderWithoutADeliveryTimeShowsNoDate(t *testing.T) {
	b := projectHandoffFixture(t)
	if body := mustPage(t, b, progressOperatorPath+"?lang=en"); strings.Contains(body, "Agreed delivery") {
		t.Error("an order without a delivery time shows a date")
	}
}

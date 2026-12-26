package identity

// cspell:words enkelt ordrenummeret

import (
	"strings"
	"testing"
)

// Each email says what the customer does next, in the language they used.
func TestMailsSayWhatHappensNext(t *testing.T) {
	for _, trial := range []struct{ lang, material, requests, addon, thisRequest, decision string }{
		{"en", "send them to ned@devantler.tech with the order number", `under "Your project requests"`, "an individual monthly add-on", "this request", "email you our decision"},
		{"da", "send det til ned@devantler.tech, og skriv ordrenummeret", `under "Dine projektforespørgsler"`, "et enkelt månedligt tilvalg", "denne forespørgsel", "sender dig vores beslutning på e-mail"},
	} {
		for _, collection := range []string{"invoice", "card", "internal"} {
			var body strings.Builder
			if err := mailTemplates.ExecuteTemplate(&body, "order-confirmation-"+trial.lang, orderMail{Collection: collection, Portal: "https://portal.example"}); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(body.String(), trial.material) != (collection != "internal") {
				t.Errorf("%s: the %s confirmation is wrong about sending material", trial.lang, collection)
			}
		}
		for _, addons := range [][]orderAddon{nil, {{ID: "statistics", Kind: "monthly", Quantity: 1, UnitMinor: 7500}}} {
			notice := monthlyBillingNotice(trial.lang, true, false, addons)
			if !strings.Contains(notice, trial.requests) || strings.Contains(notice, trial.thisRequest) ||
				strings.Contains(notice, trial.addon) != (addons != nil) {
				t.Errorf("%s: the email does not say where to end monthly billing: %s", trial.lang, notice)
			}
		}
		receipt := hostingNoticeReceipt{reportID: "reference", locale: trial.lang}.message().Body
		if !strings.Contains(receipt, trial.decision) || !strings.Contains(receipt, "ned@devantler.tech") {
			t.Errorf("%s: the report receipt has no next step: %s", trial.lang, receipt)
		}
	}
}

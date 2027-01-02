package identity

// cspell:words enkelt ordrenummeret ordresiden

import (
	"strings"
	"testing"
)

func TestOrderConfirmationWebsiteMaterials(t *testing.T) {
	for _, trial := range []struct{ lang, orderLinkLabel, upload, fallback, emailOnly string }{
		{
			lang:           "en",
			orderLinkLabel: "View your order here:",
			upload:         "Add your logo, text and photos on the order page.",
			fallback:       "You can also send them to ned@devantler.tech with the order number.",
			emailOnly:      "If your project needs a logo, text or images from you, send them to ned@devantler.tech with the order number.",
		},
		{
			lang:           "da",
			orderLinkLabel: "Se ordren her:",
			upload:         "Gem logo, tekst og billeder på ordresiden.",
			fallback:       "Du kan også sende dem til ned@devantler.tech med ordrenummeret.",
			emailOnly:      "Har projektet brug for logo, tekst eller billeder fra dig, så send det til ned@devantler.tech, og skriv ordrenummeret.",
		},
	} {
		portal := "https://portal.example/sign-in?lang=" + trial.lang + "&request=" + proposalRequestID
		for _, collection := range []string{"invoice", "card", "internal"} {
			for _, state := range []struct {
				name    string
				offered bool
			}{{"unavailable", false}, {"offered", true}} {
				t.Run(trial.lang+"/"+collection+"/"+state.name, func(t *testing.T) {
					var body strings.Builder
					if err := mailTemplates.ExecuteTemplate(&body, "order-confirmation-"+trial.lang, orderMail{
						Collection: collection, Portal: portal, MaterialsOffered: state.offered,
					}); err != nil {
						t.Fatal(err)
					}
					if !strings.Contains(body.String(), trial.orderLinkLabel+"\n"+portal+"\n") {
						t.Error("the confirmation lost the order link")
					}
					customerOrder := collection != "internal"
					for _, check := range []struct {
						phrase string
						want   bool
					}{
						{trial.upload, customerOrder && state.offered},
						{trial.fallback, customerOrder && state.offered},
						{trial.emailOnly, customerOrder && !state.offered},
					} {
						if got := strings.Contains(body.String(), check.phrase); got != check.want {
							t.Errorf("confirmation contains %q: got %t, want %t", check.phrase, got, check.want)
						}
					}
				})
			}
		}
	}
}

// Each email says what the customer does next, in the language they used.
func TestMailsSayWhatHappensNext(t *testing.T) {
	for _, trial := range []struct{ lang, requests, addon, thisRequest, decision string }{
		{"en", `under "Your project requests"`, "an individual monthly add-on", "this request", "email you our decision"},
		{"da", `under "Dine projektforespørgsler"`, "et enkelt månedligt tilvalg", "denne forespørgsel", "sender dig vores beslutning på e-mail"},
	} {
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

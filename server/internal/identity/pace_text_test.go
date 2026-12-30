package identity

// cspell:words Startdatoen

import (
	"strings"
	"testing"
)

func TestPacePriorityAtCheckout(t *testing.T) {
	b := billingFixture(t)
	for lang, words := range map[string][]string{
		"en": {"Fast Pace usually comes first", "seven days", "monthly share"},
		"da": {"Fast Pace kommer normalt først", "syv dage", "månedens andel"},
	} {
		page := mustPage(t, b, invoicePacePath+"?lang="+lang+"&edit-addons=1")
		_, hint, _ := strings.Cut(page, `id="checkout-pace-hint"`)
		hint, _, _ = strings.Cut(hint, "</p>")
		for _, word := range words {
			if !strings.Contains(hint, word) {
				t.Errorf("%s checkout omits %q", lang, word)
			}
		}
	}
}

func TestPacePlansAcrossProjects(t *testing.T) {
	for _, path := range []string{"&edit-addons=1", "&pace=pace-medium"} {
		var b *browserFixture
		if path == "&edit-addons=1" {
			b = billingFixture(t)
		} else {
			b, _ = invoicePaceFixture(t)
		}
		for lang, words := range map[string][]string{
			"en": {"You pay separately for each Pace plan", "highest paid level", "projects in the workspace", "one feature at a time"},
			"da": {"Du betaler for hvert Pace-abonnement for sig", "højeste betalte niveau", "projekter i arbejdsområdet", "én funktion ad gangen"},
		} {
			page := mustPage(t, b, invoicePacePath+"?lang="+lang+path)
			for _, word := range words {
				if !strings.Contains(page, word) {
					t.Errorf("%s %s omits %q", lang, path, word)
				}
			}
		}
	}
}

func TestPaceNoticeExplainsReceipt(t *testing.T) {
	b, _ := invoicePaceFixture(t)
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-medium"))
	deliverFixtureMail(t, b, mailFixture(t, b))
	medium, _ := findAddon("pace-medium")
	quote := paceChangeReview{Selected: &addonChoice{addonOffer: medium}, Terms: &orderTermsCopy{}}
	for lang, words := range map[string][]string{
		"en": {"Only the person who ordered", "14-day withdrawal period", "start date stays the same"},
		"da": {"Kun den, der bestilte", "fortrydelsesfristen på 14 dage", "Startdatoen er den samme"},
	} {
		_, completion := paceStartMail(quote, lang, b.site.URL, proposalRequestID)
		_, change := paceConfirmationMail(quote, saleVAT{}, lang, b.site.URL, proposalRequestID)
		page := mustPage(t, b, invoicePacePath+"?lang="+lang)
		for _, word := range words {
			for where, body := range map[string]string{"receipt": page, "completion": completion, "change": change} {
				if !strings.Contains(body, word) {
					t.Errorf("%s %s omits %q", lang, where, word)
				}
			}
		}
	}
}

func TestPaceWithdrawalShowsPreviousLevelBeforeConfirmation(t *testing.T) {
	b, _ := invoicePaceFixture(t)
	submitPaceChange(t, b, paceInvoiceForm(t, b, "pace-medium"))
	for lang, want := range map[string]string{"en": "Your Slow Pace agreement applies.", "da": "Din aftale om Slow Pace gælder."} {
		page := mustPage(t, b, invoicePacePath+"?lang="+lang)
		_, form, _ := strings.Cut(page, `action="`+invoicePacePath+`/pace-change/withdrawal"`)
		form, _, _ = strings.Cut(form, "<button")
		if !strings.Contains(form, want) {
			t.Errorf("%s withdrawal form does not show the level that comes back", lang)
		}
	}
}

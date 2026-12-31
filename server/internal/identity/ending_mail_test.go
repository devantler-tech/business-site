package identity

// cspell:words februar Derefter opsigelsen bortfalder forespørgsler måned eventuelle betalingen trukket

import (
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
)

func endingMails(messages []mail.Message) (found []mail.Message) {
	for _, m := range messages {
		if strings.Contains(m.Subject, "monthly") || strings.Contains(m.Subject, "månedlige") {
			found = append(found, m)
		}
	}
	return found
}

func expectText(t *testing.T, text string, wanted ...string) {
	t.Helper()
	for _, want := range wanted {
		if !strings.Contains(text, want) {
			t.Fatalf("%q is missing in:\n%s", want, text)
		}
	}
}

// TestCustomerEndsServicesAndIsTold ends an add-on in English and then the rest in
// Danish. Each end sends one email in the language used, also after a retry.
func TestCustomerEndsServicesAndIsTold(t *testing.T) {
	b := billingFixtureWithStatistics(t)
	m := &fakeMailer{}
	addon, _ := addonEndForm(t, b, "statistics")
	for range 2 {
		if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/addon-end", addon, b.site.URL); status != 303 {
			t.Fatal("add-on end refused", status)
		}
	}
	sent := endingMails(deliverFixtureMail(t, b, m))
	if len(sent) != 1 || sent[0].Subject != "Your monthly add-on is ending" {
		t.Fatalf("emails about the add-on: %+v", sent)
	}
	expectText(t, sent[0].Body, "You have ended Visitor statistics on order "+addon.Get("order")+".",
		"It ends before the first monthly payment", "continue at 99 DKK including VAT a month", "ned@devantler.tech")

	end := clientEndForm(t, b, "da", currentMonth(time.Now()).Format("2006-01"))
	for range 2 {
		if status, _, _ := b.request("POST", clientEndPath, end, b.site.URL); status != 303 {
			t.Fatal("end refused", status)
		}
	}
	sent = endingMails(deliverFixtureMail(t, b, m))
	if len(sent) != 2 || sent[1].Subject != "Dine månedlige ydelser stopper" {
		t.Fatalf("emails after both ends: %+v", sent)
	}
	expectText(t, sent[1].Body, "Du har opsagt hosting på ordre", "så du skal ikke betale noget for det", "Venlig hilsen")

	operatorOrderForm(t, b, "reads-the-ending-emails")
	_, page, _ := b.request("GET", "/portal/operator/requests/"+proposalRequestID+"?lang=en", nil, "")
	expectText(t, page, "<li>Add-on ending: sent", "<li>Monthly services ending: sent")
	if strings.Count(page, "<li>Order confirmation:") != 1 {
		t.Fatal("the operator sees an ending email as an order confirmation")
	}
}

func TestOperatorEndTellsTheCustomerInTheirLanguage(t *testing.T) {
	b, _, _ := bookedDanishOrder(t)
	month := currentMonth(time.Now()).AddDate(0, 2, 0)
	form, _ := operatorEndForm(t, b, "ends-the-services")
	form.Set("lang", "da") // the customer ordered in English
	for range 2 {
		if status, _, _ := b.request("POST", orderEndPath, endForm(form, month), b.site.URL); status != 303 {
			t.Fatal("operator end refused", status)
		}
	}
	sent := endingMails(deliverFixtureMail(t, b, &fakeMailer{}))
	if len(sent) != 1 {
		t.Fatalf("%d emails about the end", len(sent))
	}
	expectText(t, sent[0].Body, "We have recorded the end of hosting", "The last month you pay for is "+month.Format("January 2006")+".")
}

// TestEndingMailNeedsNoContact: a Danish customer whose contact is gone is still
// told, at the address and in the language of the order confirmation.
func TestEndingMailNeedsNoContact(t *testing.T) {
	b := billingFixture(t)
	if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/orders", orderForm(t, b, "da"), b.site.URL); status != 303 {
		t.Fatal("order refused", status)
	}
	fixtureExec(t, migrationDB(t), `DELETE FROM portal_contacts`)
	form, _ := operatorEndForm(t, b, "ends-without-a-contact")
	form.Set("lang", "en")
	if status, _, _ := b.request("POST", orderEndPath, endForm(form, currentMonth(time.Now())), b.site.URL); status != 303 {
		t.Fatal("operator end refused", status)
	}
	sent := endingMails(deliverFixtureMail(t, b, &fakeMailer{}))
	if len(sent) != 1 || sent[0].To != "client@example.invalid" || !strings.Contains(sent[0].Body, "Vi har registreret opsigelsen af hosting") {
		t.Fatalf("emails without a contact: %+v", sent)
	}
}

// TestStripeEndTellsTheCustomer: Stripe ends a subscription by itself, for example
// after failed payments. An end the customer asked for is not announced twice.
func TestStripeEndTellsTheCustomer(t *testing.T) {
	gone := map[string]any{"id": "sub_1", "ended_at": time.Now().Unix()}
	t.Run("ended by Stripe", func(t *testing.T) {
		b, _ := subscribedCardOrder(t)
		mustSend(t, b, "evt_gone", "customer.subscription.deleted", gone)
		mustSend(t, b, "evt_gone_again", "customer.subscription.deleted", gone)
		sent := endingMails(deliverFixtureMail(t, b, &fakeMailer{}))
		if len(sent) != 1 {
			t.Fatalf("%d emails about the stopped payment", len(sent))
		}
		expectText(t, sent[0].Body, "No more monthly amounts will be charged")
	})
	t.Run("stopped before the agreed month", func(t *testing.T) {
		b, _ := subscribedCardOrder(t)
		form, _ := operatorEndForm(t, b, "agrees-a-later-end")
		if status, _, _ := b.request("POST", orderEndPath, endForm(form, billingMonth("card", time.Now()).AddDate(0, 3, 0)), b.site.URL); status != 303 {
			t.Fatal("operator end refused", status)
		}
		mustSend(t, b, "evt_gone", "customer.subscription.deleted", gone)
		sent := endingMails(deliverFixtureMail(t, b, &fakeMailer{}))
		if len(sent) != 2 || sent[1].Subject != "Your monthly card payment has stopped" {
			t.Fatalf("the customer is not told that the payment stopped early: %+v", sent)
		}
	})
	t.Run("ended by the customer", func(t *testing.T) {
		b, _ := subscribedCardOrder(t)
		end := clientEndForm(t, b, "en", billingMonth("card", time.Now()).Format("2006-01"))
		if status, _, _ := b.request("POST", clientEndPath, end, b.site.URL); status != 303 {
			t.Fatal("end refused", status)
		}
		mustSend(t, b, "evt_gone", "customer.subscription.deleted", gone)
		if sent := endingMails(deliverFixtureMail(t, b, &fakeMailer{})); len(sent) != 1 || !strings.Contains(sent[0].Body, "You have ended") {
			t.Fatalf("emails about one end: %+v", sent)
		}
	})
}

// TestEndingTextNamesTheLastPaidMonth covers a service that is already paid for,
// and a company's own order, which costs nothing.
func TestEndingTextNamesTheLastPaidMonth(t *testing.T) {
	december := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	statistics := orderAddon{ID: "statistics", Kind: "monthly", Quantity: 1, UnitMinor: 7500}
	paid := orderCharge{Period: "2026-12", State: "settled"}
	order := projectOrder{ID: "FICTIONAL", Subscribed: true, Charges: []orderCharge{paid}, MonthlyMinor: 37500, MonthlyFrom: december.AddDate(0, -2, 0), Addons: []orderAddon{statistics}}
	for _, tc := range []struct {
		name, lang string
		addon      *orderAddon
		collection string
		want       []string
	}{
		{"all, Danish", "da", nil, "card", []string{"du betaler for, er december 2026. Derefter betaler du ikke længere 375 DKK inkl. moms om måneden for det."}},
		{"all, English", "en", nil, "card", []string{"you pay for is December 2026. After that, you no longer pay 375 DKK including VAT a month for it."}},
		{"add-on, Danish", "da", &statistics, "card", []string{"ikke længere 75 DKK", "fortsætter for 300 DKK inkl. moms om måneden."}},
		{"add-on, English", "en", &statistics, "card", []string{"no longer pay 75 DKK including VAT a month", "continue at 300 DKK including VAT a month."}},
		{"own order, Danish", "da", nil, "internal", []string{"Den sidste måned er december 2026. Du betaler 0 DKK."}},
		{"own order, English", "en", &statistics, "internal", []string{"The last month is December 2026. You pay 0 DKK.", "any other add-ons continue."}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			order.Collection = tc.collection
			_, body := endingMail{order: order, addon: tc.addon, last: december, byClient: true}.text(tc.lang, december)
			expectText(t, body, tc.want...)
			paidWork := "You keep the work you have paid for."
			collection := "When hosting ends, you have at least 30 days to write to us for a free copy of your content, data and code."
			if tc.lang == "da" {
				paidWork = "Du beholder det arbejde, du har betalt for."
				collection = "Når din hosting ophører, har du mindst 30 dage til at skrive til os og få dit indhold, dine data og din kode udleveret gratis."
			}
			expectText(t, body, paidWork)
			if strings.Contains(body, collection) != (tc.addon == nil) {
				t.Error("only the end of hosting should include instructions for collecting content")
			}
			question := "What could we have done better?"
			if tc.lang == "da" {
				question = "Hvad kunne vi have gjort bedre?"
			}
			if strings.Contains(body, question) != (tc.addon == nil && tc.collection != "internal") {
				t.Error("only a customer whose hosting ends should be asked what to do better")
			}
			_, recorded := endingMail{order: order, addon: tc.addon, last: december}.text("da", december)
			expectText(t, recorded, "Vi har registreret opsigelsen af ")
		})
	}
}

// TestEndingTextPromisesNoPaymentThatIsMissing: a card customer pays nothing before
// the monthly payment is set up, and a failed renewal looks like a late start.
func TestEndingTextPromisesNoPaymentThatIsMissing(t *testing.T) {
	december := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	november := orderCharge{Period: "2026-11", State: "settled"}
	refunded := orderCharge{Period: "2026-12", State: "settled", Reversal: "refunded"}
	for _, tc := range []struct {
		name       string
		subscribed bool
		charges    []orderCharge
		last       time.Time
		en, da     string
	}{
		{"payment never set up", false, []orderCharge{{Period: "acceptance", State: "settled"}}, december, "you pay nothing for it", "du skal ikke betale noget for det"},
		{"no renewal this month", true, []orderCharge{november}, december, "It ends after December 2026. No more", "Det stopper efter december 2026. Derefter bliver"},
		{"this month refunded", true, []orderCharge{refunded}, december, "It ends after December 2026.", "Det stopper efter december 2026."},
		{"a later month", true, []orderCharge{november}, december.AddDate(0, 2, 0), "The last month you pay for is February 2027.", "du betaler for, er februar 2027."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mail := endingMail{last: tc.last, order: projectOrder{ID: "FICTIONAL", Collection: "card", Subscribed: tc.subscribed, Charges: tc.charges, MonthlyMinor: 30000, MonthlyFrom: december.AddDate(0, -2, 0)}}
			_, english := mail.text("en", december.AddDate(0, 0, 19))
			_, danish := mail.text("da", december.AddDate(0, 0, 19))
			expectText(t, english, tc.en)
			expectText(t, danish, tc.da)
		})
	}
}

package identity

// cspell:words begyndt

import (
	"strings"
	"testing"
	"time"
)

// The receipt proves when the customer withdrew, so the day must be the Danish one.
func TestMailTimesNameTheDanishDay(t *testing.T) {
	for _, trial := range []struct{ name, utc, da, en string }{
		{"just after midnight in winter", "2027-01-05T23:30:00Z", "2027-01-06 00:30 (dansk tid, UTC+01:00)", "2027-01-06 00:30 (Danish time, UTC+01:00)"},
		{"just before midnight in winter", "2027-01-05T22:59:59Z", "2027-01-05 23:59 (dansk tid, UTC+01:00)", "2027-01-05 23:59 (Danish time, UTC+01:00)"},
		{"just after midnight in summer", "2027-07-05T22:00:00Z", "2027-07-06 00:00 (dansk tid, UTC+02:00)", "2027-07-06 00:00 (Danish time, UTC+02:00)"},
		{"just before midnight in summer", "2027-07-05T21:59:59Z", "2027-07-05 23:59 (dansk tid, UTC+02:00)", "2027-07-05 23:59 (Danish time, UTC+02:00)"},
		{"the first 02:30 when summer time ends", "2027-10-31T00:30:00Z", "2027-10-31 02:30 (dansk tid, UTC+02:00)", "2027-10-31 02:30 (Danish time, UTC+02:00)"},
		{"the second 02:30 when summer time ends", "2027-10-31T01:30:00Z", "2027-10-31 02:30 (dansk tid, UTC+01:00)", "2027-10-31 02:30 (Danish time, UTC+01:00)"},
	} {
		at, err := time.Parse(time.RFC3339, trial.utc)
		if err != nil {
			t.Fatal(err)
		}
		for lang, want := range map[string]string{"da": trial.da, "en": trial.en} {
			if got := danishTime(at, lang); got != want {
				t.Errorf("%s (%s) = %q, want %q", trial.name, lang, got, want)
			}
		}
	}
}

// Every amount in the confirmation says what it includes, whatever the offer's own text says.
func TestOrderConfirmationStatesVATOnEveryAmount(t *testing.T) {
	addons := []orderAddon{{ID: "contact-form", Kind: "one-time", Quantity: 1, UnitMinor: 150000}, {ID: "statistics", Kind: "monthly", Quantity: 1, UnitMinor: 7500}}
	pace := orderAddon{ID: "pace-slow", Kind: "monthly", Quantity: 1, UnitMinor: 50000}
	danish, reverse := saleVAT{Treatment: vatDanish}, saleVAT{Treatment: vatEUReverse, Country: "SE", Number: "SE556677889901"}
	for lang, lines := range map[string][]string{
		"da": {"Engangspris: 6.000 DKK inkl. moms\n", "Månedspris: 300 DKK inkl. moms forud", "1.500 DKK engang inkl. moms\n", "75 DKK om måneden inkl. moms\n", "I alt: 7.500 DKK engang og 375 DKK om måneden inkl. moms\n", "500 DKK om måneden inkl. moms, ud over", "begyndt: 875 DKK inkl. moms\n"},
		"en": {"One-time price: 6,000 DKK including VAT\n", "Monthly price: 300 DKK including VAT in advance", "1,500 DKK once including VAT\n", "75 DKK a month including VAT\n", "Total: 7,500 DKK once and 375 DKK a month including VAT\n", "500 DKK a month including VAT, on top", "started: 875 DKK including VAT\n"},
	} {
		render := func(sale saleVAT, internal bool) string {
			var body strings.Builder
			if err := mailTemplates.ExecuteTemplate(&body, "order-confirmation-"+lang, orderMail{Collection: "card", BaseOneTimeDKK: 6000, OneTimeDKK: 7500, BaseMonthlyDKK: 300, MonthlyDKK: 375,
				MonthlyStart: "2027-02", Addons: addons, Pace: &pace, VATNote: sale.Note(lang), VATSuffix: sale.mailSuffix(lang, internal)}); err != nil {
				t.Fatal(err)
			}
			return body.String()
		}
		body := render(danish, false)
		for _, line := range lines {
			if !strings.Contains(body, line) {
				t.Errorf("%s: the confirmation lacks %q", lang, line)
			}
		}
		for name, body := range map[string]string{"reverse charge": render(reverse, false), "internal": render(danish, true)} {
			if strings.Contains(body, "inkl. moms") || strings.Contains(body, "including VAT") {
				t.Errorf("%s: a %s order claims VAT", lang, name)
			}
		}
	}
}

package identity

// cspell:words cifre nummer postnummer otte virksomhedens momsnummeret

import (
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// TestContactNamesTheFieldToCorrect: a refused form says which field is wrong and what
// to write, marks only that field, links to it, and keeps what the customer typed.
func TestContactNamesTheFieldToCorrect(t *testing.T) {
	b, _, _, _ := euOrderFixture(t)
	for _, trial := range []struct {
		name, input, en, da string
		change              url.Values
	}{
		{"danish postal code", "contact-zip", "Enter a Danish postal code with four digits.", "Skriv et dansk postnummer på fire cifre.", url.Values{"zip": {"123"}}},
		{"missing street", "contact-street", "Enter your street and number.", "Skriv vej og nummer.", url.Values{"street": {""}}},
		{"missing city", "contact-city", "Enter your city.", "Skriv din by.", url.Values{"city": {" "}}},
		{"foreign postal code", "contact-zip", "Enter your postal code.", "Skriv dit postnummer.", url.Values{"country": {"DE"}, "cvr": {""}, "zip": {""}}},
		{"short CVR number", "contact-cvr", "Enter the CVR number with eight digits.", "Skriv CVR-nummeret med otte cifre.", url.Values{"cvr": {"1234"}}},
		{"CVR number without a company", "contact-cvr", "Add your company name, or leave the CVR number empty.", "Skriv virksomhedens navn, eller lad CVR-nummeret stå tomt.", url.Values{"cvr": {"12345678"}, "company": {""}}},
		{"CVR number abroad", "contact-cvr", "Leave the CVR number empty, or choose Denmark.", "Lad CVR-nummeret stå tomt, eller vælg Danmark.", url.Values{"country": {"DE"}, "cvr": {"12345678"}}},
		{"VAT number in Denmark", "contact-vat", "Leave the VAT number empty, and use the CVR number.", "Lad momsnummeret stå tomt, og brug CVR-nummeret.", url.Values{"vat_number": {"DE123456789"}}},
		{"VAT number from another country", "contact-vat", "Enter a VAT number from the country you chose, for example DE123456789.", "Skriv et momsnummer fra det land, du har valgt, fx DE123456789.", url.Values{"country": {"DE"}, "cvr": {""}, "vat_number": {"SE123456789001"}}},
		{"VAT number without a company", "contact-vat", "Add your company name, or leave the VAT number empty.", "Skriv virksomhedens navn, eller lad momsnummeret stå tomt.", url.Values{"country": {"DE"}, "cvr": {""}, "company": {""}, "vat_number": {"DE123456789"}}},
		{"unknown country", "contact-country", "Choose a country from the list.", "Vælg et land på listen.", url.Values{"country": {"US"}, "cvr": {""}}},
		{"invoice address", "contact-invoice-email", "Enter a valid email address, or leave the field empty.", "Skriv en gyldig e-mailadresse, eller lad feltet stå tomt.", url.Values{"invoice_emails": {"yes"}, "invoice_email": {"not an address"}}},
	} {
		t.Run(trial.name, func(t *testing.T) {
			for lang, want := range map[string]string{"en": trial.en, "da": trial.da} {
				var revision string
				if err := b.pool.QueryRow(t.Context(), `SELECT coalesce((SELECT revision::text FROM portal_contacts WHERE client_id='private-client-key'),'0')`).Scan(&revision); err != nil {
					t.Fatal(err)
				}
				form := contactForm(b.csrf("/portal/contact"), revision, "Fictional Client", "client@example.invalid", "Fictional Company")
				for key, value := range map[string]string{"lang": lang, "country": "DK", "cvr": "", "vat_number": "", "street": "Testvej 1", "zip": "1000", "city": "Testby"} {
					form.Set(key, value)
				}
				for key, value := range trial.change {
					form[key] = value
				}
				status, body, _ := b.request(http.MethodPost, "/portal/contact", form, b.site.URL)
				page := html.UnescapeString(body)
				if status != http.StatusBadRequest || !strings.Contains(page, `<a id="`+trial.input+`-error" href="#`+trial.input+`">`+want+`</a>`) {
					t.Fatalf("%s: status=%d, the form does not name %s", lang, status, trial.input)
				}
				_, field, _ := strings.Cut(page, ` id="`+trial.input+`"`)
				field, _, _ = strings.Cut(field, ">")
				if strings.Count(page, `aria-invalid="true"`) != 1 || !strings.Contains(field, `aria-invalid="true"`) || !strings.Contains(field, trial.input+"-error") {
					t.Errorf("%s: %s is not the one marked field: %s", lang, trial.input, field)
				}
				if !strings.Contains(page, `value="Fictional Client"`) {
					t.Errorf("%s: the typed details are gone", lang)
				}
			}
		})
	}
	t.Run("several at once", func(t *testing.T) {
		form := contactForm(b.csrf("/portal/contact"), "1", "Fictional Client", "client@example.invalid", "")
		for key, value := range map[string]string{"lang": "en", "country": "DK", "cvr": "", "street": "", "zip": "", "city": ""} {
			form.Set(key, value)
		}
		if _, body, _ := b.request(http.MethodPost, "/portal/contact", form, b.site.URL); strings.Count(body, `aria-invalid="true"`) != 3 {
			t.Error("not every missing field is named")
		}
	})
}

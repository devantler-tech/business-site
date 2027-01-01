package identity

// cspell:words almindelig cifre feltets formularen Genindlæs grænse momsnummeret nummer otte postnummer virksomhedens

import (
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"

	xhtml "golang.org/x/net/html"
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
				if status != http.StatusBadRequest || !strings.Contains(page, `<a href="#`+trial.input+`">`+want+`</a>`) {
					t.Fatalf("%s: status=%d, the form does not name %s", lang, status, trial.input)
				}
				_, field, _ := strings.Cut(page, ` id="`+trial.input+`"`)
				field, _, _ = strings.Cut(field, ">")
				if strings.Count(page, `aria-invalid="true"`) != 1 || !strings.Contains(field, `aria-invalid="true"`) || !strings.Contains(field, "contact-errors") {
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

func TestContactBasicCorrectionsOnRejectedPost(t *testing.T) {
	const (
		path          = "/portal/contact"
		storedName    = "Stored Name"
		storedEmail   = "stored@example.invalid"
		storedCompany = "Stored Company"
		draftStreet   = "Draft <Street> 1"
	)
	b := browserFixtureWithContact(t, storedName, storedEmail, storedCompany)
	draft := func(lang string) url.Values {
		form := contactForm(b.csrf(path), "1", "", "bad", strings.Repeat("C", 161))
		for key, value := range map[string]string{"lang": lang, "country": "DK", "cvr": "", "street": draftStreet, "zip": "1000", "city": "Testby"} {
			form.Set(key, value)
		}
		return form
	}
	want := []contactFieldError{
		{"contact-name", "Enter your name.", "Skriv dit navn."},
		{"contact-email", "Enter a valid email address, for example name@example.com.", "Skriv en gyldig e-mailadresse, for eksempel navn@example.com."},
		{"contact-company", "Use plain text within the field's limit.", "Brug almindelig tekst inden for feltets grænse."},
	}
	for _, trial := range []struct{ lang, conflict string }{
		{"en", "Your profile has changed since this form was opened. Reload your contact details before saving again."},
		{"da", "Din profil er ændret, siden formularen blev åbnet. Genindlæs dine kontaktoplysninger, før du gemmer igen."},
	} {
		t.Run(trial.lang, func(t *testing.T) {
			status, body, _ := b.request(http.MethodPost, path, draft(trial.lang), b.site.URL)
			if status != http.StatusBadRequest {
				t.Fatalf("rejected edit returned %d, want %d", status, http.StatusBadRequest)
			}
			doc, err := xhtml.Parse(strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			ids := checkContactCorrections(t, doc, trial.lang, "contact-name", want)
			for id, value := range map[string]string{"contact-name": "", "contact-email": "bad", "contact-company": storedCompany, "contact-street": draftStreet} {
				if field := ids[id]; field == nil || linkAttribute(field, "value") != value {
					t.Errorf("rejected edit did not render the expected value for %s", id)
				}
			}
			stale := draft(trial.lang)
			stale.Set("revision", "0")
			status, body, _ = b.request(http.MethodPost, path, stale, b.site.URL)
			if status != http.StatusConflict || !strings.Contains(body, trial.conflict) ||
				!strings.Contains(body, `name="revision" value="1"`) || strings.Contains(body, `id="contact-errors"`) {
				t.Fatalf("stale edit returned %d without the expected conflict recovery", status)
			}
			for _, value := range []string{storedName, storedEmail, storedCompany} {
				if !strings.Contains(body, `value="`+value+`"`) {
					t.Errorf("conflict did not reload %q", value)
				}
			}
		})
	}
	var unchanged bool
	if err := b.pool.QueryRow(t.Context(), `SELECT revision=1 AND name=$1 AND email=$2 AND company=$3 AND street='' FROM portal_contacts WHERE client_id='client-a'`,
		storedName, storedEmail, storedCompany).Scan(&unchanged); err != nil || !unchanged {
		t.Fatal("rejected edit changed stored contact details", err)
	}
	form := draft("en")
	form.Set("name", "Corrected Name")
	form.Set("email", "corrected@example.invalid")
	form.Set("company", "")
	if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("corrected edit returned %d, want %d", status, http.StatusSeeOther)
	}
	var saved bool
	if err := b.pool.QueryRow(t.Context(), `SELECT revision=2 AND name=$1 AND email=$2 AND company='' AND street=$3 FROM portal_contacts WHERE client_id='client-a'`,
		form.Get("name"), form.Get("email"), draftStreet).Scan(&saved); err != nil || !saved {
		t.Fatal("corrected edit did not save the contact details", err)
	}
}

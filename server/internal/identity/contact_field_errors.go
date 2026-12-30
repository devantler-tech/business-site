package identity

import (
	"net/url"
	"strings"
)

// cspell:words almindelig cifre fejl feltets grænse momsnummer momsnummeret nummer otte postnummer virksomhedens

// contactFieldError says what to correct in one field of the contact form.
type contactFieldError struct {
	Input  string // the field's element ID
	EN, DA string
}

// Text is the correction in the customer's language.
func (e contactFieldError) Text(lang string) string {
	if lang == "da" {
		return e.DA
	}
	return e.EN
}

// Correction gives the field the same guidance as its link in the error summary.
func (p contactPageData) Correction(input string) string {
	for _, issue := range p.FieldErrors {
		if issue.Input == input {
			return issue.Text(p.Lang)
		}
	}
	return ""
}

// billingErrors lists what is wrong in the billing part of a contact form, in the order
// of its fields. The same rules decide whether the form is saved.
func billingErrors(b billingDetails, company string) []contactFieldError {
	var found []contactFieldError
	add := func(input, en, da string) { found = append(found, contactFieldError{"contact-" + input, en, da}) }
	danish, abroad := b.Country == countryDenmark, euCountry(b.Country)
	served := danish || abroad
	if !served && b.Country != "" && b.Country != countryOther {
		add("country", "Choose a country from the list.", "Vælg et land på listen.")
	}
	text := func(input, value string, limit int, en, da string) {
		switch {
		case contactText(value, limit, served):
		case value == "":
			add(input, en, da)
		default:
			add(input, "Use plain text within the field's limit.", "Brug almindelig tekst inden for feltets grænse.")
		}
	}
	text("street", b.Street, 160, "Enter your street and number.", "Skriv vej og nummer.")
	if danish && !danishZip.MatchString(b.Zip) {
		add("zip", "Enter a Danish postal code with four digits.", "Skriv et dansk postnummer på fire cifre.")
	} else {
		text("zip", b.Zip, 16, "Enter your postal code.", "Skriv dit postnummer.")
	}
	text("city", b.City, 80, "Enter your city.", "Skriv din by.")
	switch {
	case b.CVR == "":
	case !danish:
		add("cvr", "Leave the CVR number empty, or choose Denmark.", "Lad CVR-nummeret stå tomt, eller vælg Danmark.")
	case !danishCVR.MatchString(b.CVR):
		add("cvr", "Enter the CVR number with eight digits.", "Skriv CVR-nummeret med otte cifre.")
	case company == "":
		add("cvr", "Add your company name, or leave the CVR number empty.", "Skriv virksomhedens navn, eller lad CVR-nummeret stå tomt.")
	}
	switch {
	case b.VATNumber == "":
	case danish:
		add("vat", "Leave the VAT number empty, and use the CVR number.", "Lad momsnummeret stå tomt, og brug CVR-nummeret.")
	case !abroad:
		add("vat", "Leave the VAT number empty, or choose the EU country it is from.", "Lad momsnummeret stå tomt, eller vælg det EU-land, det er fra.")
	case !euVAT.MatchString(b.VATNumber) || !strings.HasPrefix(b.VATNumber, vatPrefix(b.Country)):
		add("vat", "Enter a VAT number from the country you chose, for example DE123456789.", "Skriv et momsnummer fra det land, du har valgt, fx DE123456789.")
	case company == "":
		add("vat", "Add your company name, or leave the VAT number empty.", "Skriv virksomhedens navn, eller lad momsnummeret stå tomt.")
	}
	return found
}

// contactFieldErrors explains a contact form refused for an email address or its billing
// part. A form without a wrong field was refused for its country, which is offered only
// while EU sales are on.
func contactFieldErrors(form url.Values) []contactFieldError {
	var found []contactFieldError
	if correction, wrong := emailCorrection("contact-email", submittedEmail(form)); wrong {
		found = append(found, correction)
	}
	found = append(found, billingErrors(billingInput(form), strings.TrimSpace(form.Get("company")))...)
	found = append(found, optionalEmailErrors("contact-invoice-email", strings.TrimSpace(form.Get("invoice_email")))...)
	if len(found) == 0 {
		found = append(found, contactFieldError{"contact-country", "Choose a country from the list.", "Vælg et land på listen."})
	}
	return found
}

// savedEmailErrors lists the saved addresses that we cannot send email to.
func savedEmailErrors(d contactData) []contactFieldError {
	var found []contactFieldError
	if correction, wrong := emailCorrection("contact-email", d.Email); wrong && d.Email != "" {
		found = append(found, correction)
	}
	return append(found, optionalEmailErrors("contact-invoice-email", d.InvoiceEmail)...)
}

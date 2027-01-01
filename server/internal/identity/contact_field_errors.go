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

// FocusCorrection moves focus only when a submission was refused.
func (p contactPageData) FocusCorrection(input string) bool {
	return p.FocusErrors && len(p.FieldErrors) > 0 && p.FieldErrors[0].Input == input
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

func contactInput(form url.Values) contactData {
	return contactData{Name: form.Get("name"), Email: submittedEmail(form), Company: form.Get("company")}
}

// contactDetailsErrors checks the first three fields in their display order.
func contactDetailsErrors(d contactData) []contactFieldError {
	var found []contactFieldError
	const plainEN = "Use plain text within the field's limit."
	const plainDA = "Brug almindelig tekst inden for feltets grænse."
	switch {
	case contactText(d.Name, contactNameLimit, true):
	case strings.TrimSpace(d.Name) == "":
		found = append(found, contactFieldError{"contact-name", "Enter your name.", "Skriv dit navn."})
	default:
		found = append(found, contactFieldError{"contact-name", plainEN, plainDA})
	}
	if correction, wrong := emailCorrection("contact-email", d.Email); wrong {
		found = append(found, correction)
	}
	if !contactText(d.Company, contactCompanyLimit, false) {
		found = append(found, contactFieldError{"contact-company", plainEN, plainDA})
	}
	return found
}

// contactFieldErrors explains a form refused for its contact details or billing.
// With no field errors, the selected country is unavailable.
func contactFieldErrors(form url.Values) []contactFieldError {
	details := contactInput(form)
	found := contactDetailsErrors(details)
	found = append(found, billingErrors(billingInput(form), strings.TrimSpace(details.Company))...)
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

package identity

import (
	"errors"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// contactBillingReference is the reviewed billing section of an empty profile,
// written independently of the template.
var contactBillingReference = map[string]string{
	"en": contactBillingMarkup("Billing details", "Fill these in before you order. We use them for your invoice and card payment. If you choose Denmark, we also need your address.",
		"Country", "Choose a country", "Denmark", "Another country", "Street and number", "Postal code", "City", "CVR number (Danish companies only)") +
		contactInvoiceMarkup("Email the invoice after each card payment", "Yes", "No", "Different email for invoices (optional)",
			"For example, the address of your accounting software. If it is empty, we use your contact email. You can always get your invoices from your order."),
	"da": contactBillingMarkup("Fakturaoplysninger", "Udfyld dem, før du bestiller. Vi bruger dem til din faktura og kortbetaling. Vælger du Danmark, skal vi også bruge din adresse.",
		"Land", "Vælg land", "Danmark", "Et andet land", "Vej og nummer", "Postnummer", "By", "CVR-nummer (kun danske virksomheder)") +
		contactInvoiceMarkup("Send fakturaen på e-mail efter hver kortbetaling", "Ja", "Nej", "Anden e-mail til fakturaer (valgfri)",
			"Skriv fx adressen til dit regnskabsprogram. Er feltet tomt, bruger vi din kontakt-e-mail. Du kan altid hente dine fakturaer under din ordre."),
}

func contactBillingMarkup(legend, help, country, choose, denmark, other, street, zip, city, cvr string) string {
	return `<fieldset class="contact-billing" aria-describedby="contact-billing-help"><legend>` + legend + `</legend>` +
		`<p id="contact-billing-help">` + help + `</p>` +
		`<label for="contact-country">` + country + `</label><select id="contact-country" name="country">` +
		`<option value="">` + choose + `</option><option value="DK">` + denmark + `</option><option value="other">` + other + `</option></select>` +
		`<label for="contact-street">` + street + `</label><input id="contact-street" name="street" value="" autocomplete="address-line1" maxlength="160"/>` +
		`<label for="contact-zip">` + zip + `</label><input id="contact-zip" name="zip" value="" autocomplete="postal-code" maxlength="16"/>` +
		`<label for="contact-city">` + city + `</label><input id="contact-city" name="city" value="" autocomplete="address-level2" maxlength="80"/>` +
		`<label for="contact-cvr">` + cvr + `</label><input id="contact-cvr" name="cvr" value="" inputmode="numeric" maxlength="16"/>`
}

func contactInvoiceMarkup(send, yes, no, other, help string) string {
	return `<label for="contact-invoice-emails">` + send + `</label><select id="contact-invoice-emails" name="invoice_emails" aria-describedby="contact-invoice-help">` +
		`<option value="yes" selected="">` + yes + `</option><option value="no">` + no + `</option></select>` +
		`<label for="contact-invoice-email">` + other + `</label><input id="contact-invoice-email" type="email" name="invoice_email" value="" maxlength="254" aria-describedby="contact-invoice-help"/>` +
		`<p id="contact-invoice-help">` + help + `</p></fieldset>`
}

// checkContactBilling requires the exact billing section directly before the save
// button, and returns the rest of the page for the frozen checks.
func checkContactBilling(markup, lang string) (string, error) {
	doc, err := html.Parse(strings.NewReader(markup))
	if err != nil {
		return "", err
	}
	var sections []*html.Node
	for n := range doc.Descendants() {
		if n.Type == html.ElementNode && n.Data == "fieldset" {
			sections = append(sections, n)
		}
	}
	if len(sections) != 1 {
		return "", errors.New("contact billing section is missing or duplicated")
	}
	section := sections[0]
	next := section.NextSibling
	for next != nil && next.Type == html.TextNode && strings.TrimSpace(next.Data) == "" {
		next = next.NextSibling
	}
	if !maintenanceRendered(section) || section.Parent.Data != "form" || linkAttribute(section.Parent, "class") != "contact-form" ||
		next == nil || next.Data != "button" {
		return "", errors.New("contact billing section moved")
	}
	var got, rest strings.Builder
	if err := html.Render(&got, section); err != nil {
		return "", err
	}
	if strings.ReplaceAll(got.String(), "\n", "") != contactBillingReference[lang] {
		return "", errors.New("contact billing section differs from its reference")
	}
	section.Parent.RemoveChild(section)
	err = html.Render(&rest, doc)
	return rest.String(), err
}

func TestContactBillingReferenceRejections(t *testing.T) {
	for _, page := range maintenanceContactPages(t) {
		lang := "en"
		if strings.HasSuffix(page.uri, "lang=da") {
			lang = "da"
		}
		if _, err := checkContactBilling(page.markup, lang); err != nil {
			t.Fatal(err)
		}
		for name, change := range map[string][2]string{
			"hidden section": {`<fieldset class="contact-billing"`, `<fieldset hidden class="contact-billing"`},
			"disabled":       {`<fieldset class="contact-billing"`, `<fieldset disabled class="contact-billing"`},
			"renamed field":  {`name="cvr"`, `name="vat"`},
			"lost label":     {`<label for="contact-zip">`, `<label>`},
			"lost help":      {`<p id="contact-billing-help">`, `<p>`},
			"preselected":    {`<option value="DK">`, `<option value="DK" selected>`},
		} {
			bad := strings.Replace(page.markup, change[0], change[1], 1)
			if bad == page.markup {
				t.Fatalf("%s: the control changed nothing", name)
			}
			if _, err := checkContactBilling(bad, lang); err == nil {
				t.Errorf("%s was accepted", name)
			}
		}
	}
}

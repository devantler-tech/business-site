package identity

import (
	"net/url"
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// Each field keeps its own help and correction. The linked summary remains available
// for people who want to jump directly to a particular mistake.
func TestContactCorrectionsBesideFields(t *testing.T) {
	for _, lang := range []string{"en", "da"} {
		for _, country := range []string{"DK", "unknown"} {
			p := maintenancePage(lang, "")
			p.EUCountries = offeredEUCountries(true, "")
			p.FieldErrors = contactFieldErrors(url.Values{
				"country": {country}, "zip": {"123"}, "cvr": {"12"}, "vat_number": {"DE123456789"},
				"email": {"invalid"}, "invoice_email": {"invalid"},
			})
			doc, _ := serviceQuoteRender(t, "contact.html", p)
			ids := map[string]*html.Node{}
			for n := range doc.Descendants() {
				if id := linkAttribute(n, "id"); id != "" {
					if ids[id] != nil {
						t.Fatalf("duplicate id %q", id)
					}
					ids[id] = n
				}
			}
			for _, problem := range p.FieldErrors {
				field := ids[problem.Input]
				if field == nil || linkAttribute(field, "aria-invalid") != "true" {
					t.Fatalf("unmarked field %s", problem.Input)
				}
				message := field.NextSibling
				for message != nil && message.Type == html.TextNode && strings.TrimSpace(message.Data) == "" {
					message = message.NextSibling
				}
				if !maintenanceRendered(message) || maintenanceText(message) != problem.Text(lang) {
					t.Errorf("%s field %s lacks its own visible correction", lang, problem.Input)
					continue
				}
				descriptions := strings.Fields(linkAttribute(field, "aria-describedby"))
				if !slices.Contains(descriptions, linkAttribute(message, "id")) || slices.Contains(descriptions, "contact-errors") {
					t.Errorf("%s field %s must describe its own correction", lang, problem.Input)
				}
			}
			for field, help := range map[string]string{"contact-email": "contact-pending", "contact-vat": "contact-vat-help", "contact-invoice-email": "contact-invoice-help"} {
				if !slices.Contains(strings.Fields(linkAttribute(ids[field], "aria-describedby")), help) {
					t.Errorf("%s lost %s", field, help)
				}
			}
		}
	}
}

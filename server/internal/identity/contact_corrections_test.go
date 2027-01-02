package identity

// cspell:words almindelig feltets grænse

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// Each field keeps its own help and correction. The linked summary remains available
// for people who want to jump directly to a particular mistake.
func TestContactCorrectionsBesideFields(t *testing.T) {
	render := func(lang string, form url.Values) (*html.Node, []contactFieldError) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/portal/contact?lang="+lang, nil)
		r.PostForm = form
		p := (&browser{}).contactPage(r, contactData{}, "billing", false)
		p.EUCountries = offeredEUCountries(true, "")
		doc, _ := serviceQuoteRender(t, "contact.html", p)
		return doc, p.FieldErrors
	}
	for _, lang := range []string{"en", "da"} {
		for _, country := range []string{"DK", "unknown"} {
			doc, problems := render(lang, url.Values{
				"name":    {"Fictional Client"},
				"country": {country}, "zip": {"123"}, "cvr": {"12"}, "vat_number": {"DE123456789"},
				"email": {"invalid"}, "invoice_email": {"invalid"},
			})
			ids := checkContactCorrections(t, doc, lang, "contact-email", problems)
			for field, help := range map[string]string{"contact-email": "contact-pending", "contact-vat": "contact-vat-help", "contact-invoice-email": "contact-invoice-help"} {
				if input := ids[field]; input == nil || !slices.Contains(strings.Fields(linkAttribute(input, "aria-describedby")), help) {
					t.Errorf("%s lost %s", field, help)
				}
			}
		}
		for _, trial := range []struct{ name, company, input string }{
			{strings.Repeat("N", 121), "", "contact-name"},
			{"Fictional Client", strings.Repeat("C", 161), "contact-company"},
		} {
			doc, _ := render(lang, url.Values{
				"name": {trial.name}, "email": {"client@example.invalid"}, "company": {trial.company},
			})
			checkContactCorrections(t, doc, lang, trial.input, []contactFieldError{
				{trial.input, "Use plain text within the field's limit.", "Brug almindelig tekst inden for feltets grænse."},
			})
		}
	}
}

func checkContactCorrections(t *testing.T, doc *html.Node, lang, focus string, want []contactFieldError) map[string]*html.Node {
	t.Helper()
	ids := map[string]*html.Node{}
	var invalid, autofocus []string
	for node := range doc.Descendants() {
		id := linkAttribute(node, "id")
		if id != "" {
			if ids[id] != nil {
				t.Fatalf("duplicate id %q", id)
			}
			ids[id] = node
		}
		if linkAttribute(node, "aria-invalid") == "true" {
			invalid = append(invalid, id)
		}
		if serviceQuoteHasAttr(node, "autofocus") {
			autofocus = append(autofocus, id)
		}
	}
	if !slices.Equal(autofocus, []string{focus}) {
		t.Errorf("%s autofocus = %q, want only %q", lang, autofocus, focus)
	}
	summary := ids["contact-errors"]
	if !maintenanceRendered(summary) {
		t.Fatal("missing visible correction summary")
	}
	links := serviceQuoteElements(summary, "a")
	if len(links) != len(want) || len(invalid) != len(want) {
		t.Fatalf("%s has %d summary links and invalid fields %q, want %d of each", lang, len(links), invalid, len(want))
	}
	for i, problem := range want {
		if invalid[i] != problem.Input || !maintenanceRendered(links[i]) || linkAttribute(links[i], "href") != "#"+problem.Input || maintenanceText(links[i]) != problem.Text(lang) {
			t.Errorf("%s correction %d does not mark and link to %s in form order", lang, i+1, problem.Input)
		}
		field := ids[problem.Input]
		if !maintenanceRendered(field) {
			t.Fatalf("missing visible field %s", problem.Input)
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
		if id := linkAttribute(message, "id"); id == "" || !slices.Contains(descriptions, id) || slices.Contains(descriptions, "contact-errors") {
			t.Errorf("%s field %s must describe its own correction", lang, problem.Input)
		}
	}
	return ids
}

package identity

import (
	"bytes"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/webapp"
)

func TestOperatorOverviewOffersOneCustomerEntry(t *testing.T) {
	templates := pages("", "https://example.invalid", webapp.ReleaseVersion{})
	for _, lang := range []string{"en", "da"} {
		for _, company := range []bool{false, true} {
			var page bytes.Buffer
			data := pageData{Lang: lang, Kind: "operator", Title: "Operator workspace", CSRF: "fixture",
				CompanyAvailable: company}
			if err := templates.ExecuteTemplate(&page, "operator.html", data); err != nil {
				t.Fatal(err)
			}
			html := page.String()
			sentence := map[string]string{"en": "try the portal as a customer with test payments.", "da": "prøve portalen som kunde med testbetalinger."}[lang]
			_, content, ok := strings.Cut(html, `id="main"`)
			if !ok || strings.Contains(content, sentence) != company || strings.Contains(content, "/company/enter?") != company || strings.Contains(html, "/operator/practice") {
				t.Fatalf("lang=%s company available=%t: wrong workspace entry in main content", lang, company)
			}
			companyAction := strings.Contains(html, `action="/company/enter?lang=`+lang+`"`)
			previewAction := strings.Contains(html, `action="/preview?lang=`+lang+`"`)
			if companyAction != company || previewAction {
				t.Fatalf("lang=%s company available=%t: company action=%t, preview action=%t", lang, company, companyAction, previewAction)
			}
		}
	}
}

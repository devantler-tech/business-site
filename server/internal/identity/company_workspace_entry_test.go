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
				CompanyAvailable: company, PreviewAvailable: true}
			if err := templates.ExecuteTemplate(&page, "operator.html", data); err != nil {
				t.Fatal(err)
			}
			html := page.String()
			companyAction := strings.Contains(html, `action="/company/enter?lang=`+lang+`"`)
			previewAction := strings.Contains(html, `action="/preview?lang=`+lang+`"`)
			if companyAction != company || previewAction == company {
				t.Fatalf("lang=%s company available=%t: company action=%t, preview action=%t", lang, company, companyAction, previewAction)
			}
		}
	}
}

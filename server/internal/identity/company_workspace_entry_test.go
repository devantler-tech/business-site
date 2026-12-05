package identity

import (
	"bytes"
	"net/http"
	"net/http/httptest"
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
			companyAction := strings.Contains(html, `action="/company/enter?lang=`+lang+`"`)
			previewAction := strings.Contains(html, `action="/preview?lang=`+lang+`"`)
			if companyAction != company || previewAction {
				t.Fatalf("lang=%s company available=%t: company action=%t, preview action=%t", lang, company, companyAction, previewAction)
			}
		}
	}
}

func TestRetiringPracticePreservesExitForExistingSessions(t *testing.T) {
	foundation := &Foundation{clientPreview: &Foundation{}, previewSessions: true}
	foundation.RetirePracticeEntry()
	routes, err := (&browser{foundation: foundation}).routes()
	if err != nil {
		t.Fatal(err)
	}
	if routes.audience(httptest.NewRequest(http.MethodPost, "/portal/preview", nil)) != 0 ||
		routes.audience(httptest.NewRequest(http.MethodPost, "/portal/preview/leave", nil)) != sharedAudience {
		t.Fatal("practice must refuse new entry and still let an existing session leave")
	}
}

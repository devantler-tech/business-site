package identity

import (
	"net/url"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func TestOperatorHostedContentInventoryForm(t *testing.T) {
	action := "/portal/operator/requests/" + proposalRequestID + "/content-inventory"
	for _, locale := range []struct{ lang, heading string }{
		{"en", "Hosted records"}, {"da", "Gemte data"},
	} {
		t.Run(locale.lang, func(t *testing.T) {
			page := triagePageData{
				pageData: pageData{Lang: locale.lang, CSRF: "fixture-token"},
				Detail:   true,
				Requests: []projectRequest{{ID: proposalRequestID, Ordered: true}},
			}
			page.Progress.RepositoryEditable = true
			_, body := serviceQuoteRender(t, "triage.html", page)
			if strings.Contains(body, action) {
				t.Fatal("an empty content status must hide the operator form")
			}
			page.Progress.RepositoryEditable = false

			for _, current := range []struct {
				status   string
				revision int64
			}{{"undecided", 0}, {"none", 17}, {"records", 19}} {
				t.Run(current.status, func(t *testing.T) {
					page.Progress.ContentStatus, page.Progress.ContentRevision = current.status, current.revision
					doc, body := serviceQuoteRender(t, "triage.html", page)
					if !strings.Contains(body, `id="project-content-inventory" tabindex="-1">`+locale.heading+`</h3>`) {
						t.Fatal("the localized heading is missing")
					}
					var form *html.Node
					for _, candidate := range serviceQuoteElements(doc, "form") {
						if serviceQuoteAttr(candidate, "action") == action {
							if form != nil {
								t.Fatal("duplicate content inventory form")
							}
							form = candidate
						}
					}
					if form == nil || serviceQuoteAttr(form, "method") != "post" {
						t.Fatal("the native content inventory POST form is missing")
					}
					want := url.Values{
						"csrf_token": {"fixture-token"},
						"lang":       {locale.lang},
						"expected":   {strconv.FormatInt(current.revision, 10)},
						"content":    {current.status},
					}
					if got := serviceQuoteFormValues(form); got.Encode() != want.Encode() {
						t.Fatal("the form must post the token, language, current revision and selected content status")
					}
					controls := serviceQuoteControls(form)["content"]
					if len(controls) != 1 || controls[0].Data != "select" {
						t.Fatal("content status must be a select")
					}
					options := serviceQuoteElements(controls[0], "option")
					if len(options) != 3 {
						t.Fatal("the select must have exactly three inventory statuses")
					}
					for index, status := range []string{"undecided", "none", "records"} {
						if serviceQuoteAttr(options[index], "value") != status ||
							serviceQuoteHasAttr(options[index], "selected") != (status == current.status) {
							t.Errorf("unexpected option or selection for status %q", status)
						}
					}
				})
			}
		})
	}
}

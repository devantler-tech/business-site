package identity

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// The browser suite also follows each fragment with scripting disabled.
func TestOperatorProjectHasOneNextStep(t *testing.T) {
	for _, lang := range []string{"en", "da"} {
		b := new(browser)
		req := httptest.NewRequest("GET", "/portal/operator/requests/"+proposalRequestID+"?lang="+lang, nil)
		request := projectRequest{ID: proposalRequestID, Title: "Bakery", Product: "website"}
		p := b.triagePage(req, []projectRequest{request}, request.ID, triageListQuery{})
		check := func(target string, links ...string) {
			t.Helper()
			var out strings.Builder
			if err := browserPage.ExecuteTemplate(&out, "triage.html", p); err != nil {
				t.Fatal(err)
			}
			_, after, found := strings.Cut(out.String(), `class="project-next"`)
			top, _, closed := strings.Cut(after, "</div>\n<nav")
			if !found || !closed || strings.Count(top, `class="button"`) != 1 || !strings.Contains(top, `href="#`+target+`"`) {
				t.Fatalf("%s: expected one next step to %q", lang, target)
			}
			for _, id := range append(links, target) {
				if !strings.Contains(out.String(), `href="#`+id+`"`) || strings.Count(out.String(), `id="`+id+`"`) != 1 {
					t.Errorf("%s: expected one destination for %s", lang, id)
				}
			}
		}
		b.proposalPresentation(req, &p, nil)
		check("offer-editor-title", "project")
		p.SharingEnabled, p.ExpectedVersion = true, 1
		p.Proposals = []projectProposal{{Version: 1}}
		check("latest-private-offer", "offer-editor-title")
		p.Requests[0].Ordered = true
		p.Progress = projectProgressPage{Key: request.ID, Status: "in-progress", RepositoryEditable: true, NewsAvailable: true, Website: &hostedWebsite{Request: request.ID, Address: fixtureWebsite, Result: "unchecked"}, ContentStatus: "none"}
		check("update-status", "project-progress", "hosted-website", "project-repository", "project-news", "project-content-inventory")
		p.Progress.Feedback = &projectFeedback{Answer: "question"}
		check("customer-feedback")
		p.WorkStops = []workStop{{Sequence: 4, Reason: "money"}, {Task: "task", Sequence: 9, Reason: "legal"}}
		check("work-answer")
		for _, id := range []string{"4", "9", "20"} {
			p.selectQuestion(id)
			var held strings.Builder
			if err := browserPage.ExecuteTemplate(&held, "triage.html", p); err != nil {
				t.Fatal(err)
			}
			body := held.String()
			if id == "20" {
				if strings.Contains(body, "/work-answer\"") {
					t.Fatal("old link selected a different question")
				}
				continue
			}
			if strings.Count(body, "/work-answer\"") != 1 || !strings.Contains(body, "question="+id+"#work-answer") ||
				!strings.Contains(body, "name=\"seen\" value=\""+id+"\"") || !strings.Contains(p.LanguageURL, "question="+id) {
				t.Fatalf("expected one answer for question %s", id)
			}
		}
	}
}
